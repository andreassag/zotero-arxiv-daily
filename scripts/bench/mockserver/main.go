// Recommend new arxiv papers of your interest weekly according to your Zotero library.
// Copyright (C) 2026  Andreas Sagen

// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.

// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

// Command mockserver provides hermetic local HTTP and SMTP endpoints for benchmarking
// the Scaleway Serverless Container image under realistic weekly payload sizes.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type stats struct {
	ZoteroCalls     int64 `json:"zotero_calls"`
	BiorxivCalls    int64 `json:"biorxiv_calls"`
	ArxivCalls      int64 `json:"arxiv_calls"`
	EmbeddingCalls  int64 `json:"embedding_calls"`
	EmbeddingTexts  int64 `json:"embedding_texts"`
	ChatCalls       int64 `json:"chat_calls"`
	AffiliationHits int64 `json:"affiliation_hits"`
	EmailsReceived  int64 `json:"emails_received"`
}

func main() {
	httpAddr := flag.String("http-addr", "127.0.0.1:18080", "Listen address for mock HTTP APIs")
	smtpAddr := flag.String("smtp-addr", "127.0.0.1:12525", "Listen address for mock SMTP sink")
	zoteroItems := flag.Int("zotero-items", 300, "Number of Zotero corpus items to serve")
	biorxivPapers := flag.Int("biorxiv-papers", 500, "Number of bioRxiv weekly papers to serve")
	arxivPapers := flag.Int("arxiv-papers", 0, "Number of arXiv weekly papers to serve")
	embedDims := flag.Int("embed-dims", 3072, "Embedding vector dimensionality")
	flag.Parse()

	// Precompute a small pool of deterministic embedding vectors and pre-marshal JSON snippets
	// so the mock server never bottlenecks the container under test.
	const poolSize = 8
	vecJSON := make([]string, poolSize)
	for p := 0; p < poolSize; p++ {
		var sb strings.Builder
		sb.WriteByte('[')
		for d := 0; d < *embedDims; d++ {
			if d > 0 {
				sb.WriteByte(',')
			}
			val := math.Sin(float64(p*17+d) * 0.01)
			sb.WriteString(strconv.FormatFloat(val, 'f', 6, 64))
		}
		sb.WriteByte(']')
		vecJSON[p] = sb.String()
	}

	sampleAbstract := strings.Repeat("We investigate scalable computational methods for multi-modal biological sequence modeling, evaluating zero-shot generalization across diverse genomic and proteomic benchmarks with strong statistical robustness. ", 7)
	sampleTLDR := "This paper introduces a scalable computational method for multi-modal biological sequence analysis. It improves benchmark accuracy across diverse genomic datasets while reducing compute cost."

	var st stats

	// Start SMTP sink.
	smtpLn, err := net.Listen("tcp", *smtpAddr)
	if err != nil {
		log.Fatalf("failed to listen SMTP on %s: %v", *smtpAddr, err)
	}
	go serveSMTP(smtpLn, &st.EmailsReceived)

	mux := http.NewServeMux()

	mux.HandleFunc("/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(stats{
			ZoteroCalls:     atomic.LoadInt64(&st.ZoteroCalls),
			BiorxivCalls:    atomic.LoadInt64(&st.BiorxivCalls),
			ArxivCalls:      atomic.LoadInt64(&st.ArxivCalls),
			EmbeddingCalls:  atomic.LoadInt64(&st.EmbeddingCalls),
			EmbeddingTexts:  atomic.LoadInt64(&st.EmbeddingTexts),
			ChatCalls:       atomic.LoadInt64(&st.ChatCalls),
			AffiliationHits: atomic.LoadInt64(&st.AffiliationHits),
			EmailsReceived:  atomic.LoadInt64(&st.EmailsReceived),
		})
	})

	// Zotero collections & items
	mux.HandleFunc("/zotero/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&st.ZoteroCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/collections") {
			type colData struct {
				Name             string `json:"name"`
				ParentCollection any    `json:"parentCollection"`
			}
			type col struct {
				Key  string  `json:"key"`
				Data colData `json:"data"`
			}
			cols := make([]col, 20)
			for i := range cols {
				var parent any = false
				if i > 0 {
					parent = fmt.Sprintf("COL%d", i/4)
				}
				cols[i] = col{Key: fmt.Sprintf("COL%d", i), Data: colData{Name: fmt.Sprintf("topic-%d", i), ParentCollection: parent}}
			}
			_ = json.NewEncoder(w).Encode(cols)
			return
		}

		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		w.Header().Set("Total-Results", strconv.Itoa(*zoteroItems))

		end := start + limit
		if end > *zoteroItems {
			end = *zoteroItems
		}
		type itemData struct {
			Title        string   `json:"title"`
			AbstractNote string   `json:"abstractNote"`
			DateAdded    string   `json:"dateAdded"`
			Collections  []string `json:"collections"`
		}
		type item struct {
			Key  string   `json:"key"`
			Data itemData `json:"data"`
		}
		now := time.Now().UTC()
		page := make([]item, 0, max(0, end-start))
		for i := start; i < end; i++ {
			page = append(page, item{
				Key: fmt.Sprintf("ITEM%d", i),
				Data: itemData{
					Title:        fmt.Sprintf("Zotero Corpus Paper %d", i),
					AbstractNote: sampleAbstract,
					DateAdded:    now.Add(-time.Duration(i) * 12 * time.Hour).Format(time.RFC3339),
					Collections:  []string{fmt.Sprintf("COL%d", i%20)},
				},
			})
		}
		_ = json.NewEncoder(w).Encode(page)
	})

	// bioRxiv / medRxiv paginated API
	mux.HandleFunc("/rxiv/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&st.BiorxivCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		cursor := 0
		if len(parts) >= 5 {
			cursor, _ = strconv.Atoi(parts[4])
		}
		const pageSize = 100
		end := cursor + pageSize
		if end > *biorxivPapers {
			end = *biorxivPapers
		}
		cats := []string{"bioinformatics", "genomics", "synthetic biology", "microbiology"}
		today := time.Now().UTC().Format("2006-01-02")

		type msg struct {
			Status string `json:"status"`
			Total  int    `json:"total"`
			Count  int    `json:"count"`
		}
		type entry struct {
			DOI      string `json:"doi"`
			Title    string `json:"title"`
			Authors  string `json:"authors"`
			Abstract string `json:"abstract"`
			Date     string `json:"date"`
			Category string `json:"category"`
			Version  string `json:"version"`
		}
		items := make([]entry, 0, max(0, end-cursor))
		for i := cursor; i < end; i++ {
			items = append(items, entry{
				DOI:      fmt.Sprintf("10.1101/2026.12.25.%06d", i),
				Title:    fmt.Sprintf("Weekly bioRxiv Preprint %d on *E. coli* Engineering", i),
				Authors:  "Smith, J.; Doe, A.; Lee, C.; Kim, D.; Brown, E.; Wu, F.",
				Abstract: sampleAbstract,
				Date:     today,
				Category: cats[i%len(cats)],
				Version:  "1",
			})
		}
		_ = json.NewEncoder(w).Encode(struct {
			Messages   []msg   `json:"messages"`
			Collection []entry `json:"collection"`
		}{
			Messages:   []msg{{Status: "ok", Total: *biorxivPapers, Count: len(items)}},
			Collection: items,
		})
	})

	// arXiv paginated Atom XML API
	mux.HandleFunc("/arxiv", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&st.ArxivCalls, 1)
		w.Header().Set("Content-Type", "application/atom+xml")
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		maxRes, _ := strconv.Atoi(r.URL.Query().Get("max_results"))
		if maxRes <= 0 {
			maxRes = 200
		}
		end := start + maxRes
		if end > *arxivPapers {
			end = *arxivPapers
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, `<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom" xmlns:opensearch="http://a9.com/-/spec/opensearch/1.1/" xmlns:arxiv="http://arxiv.org/schemas/atom"><opensearch:totalResults>%d</opensearch:totalResults>`, *arxivPapers)
		for i := start; i < end; i++ {
			fmt.Fprintf(&sb, `<entry><id>http://arxiv.org/abs/2612.%05dv1</id><title>Weekly arXiv Paper %d</title><summary>%s</summary><author><name>Author A</name></author><author><name>Author B</name></author><arxiv:primary_category term="cs.AI"/><link title="pdf" href="http://arxiv.org/pdf/2612.%05dv1" rel="related" type="application/pdf"/></entry>`, i, i, sampleAbstract, i)
		}
		sb.WriteString("</feed>")
		_, _ = w.Write([]byte(sb.String()))
	})

	// OpenAI-compatible embeddings endpoint
	mux.HandleFunc("/openai/embeddings", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&st.EmbeddingCalls, 1)
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		atomic.AddInt64(&st.EmbeddingTexts, int64(len(req.Input)))

		w.Header().Set("Content-Type", "application/json")
		var sb strings.Builder
		sb.WriteString(`{"object":"list","data":[`)
		for i := range req.Input {
			if i > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `{"object":"embedding","index":%d,"embedding":%s}`, i, vecJSON[i%poolSize])
		}
		fmt.Fprintf(&sb, `],"model":"gemini-embedding-2","usage":{"prompt_tokens":%d,"total_tokens":%d}}`, len(req.Input)*100, len(req.Input)*100)
		_, _ = w.Write([]byte(sb.String()))
	})

	// OpenAI-compatible chat completions endpoint (TL;DRs)
	mux.HandleFunc("/openai/chat/completions", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&st.ChatCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-bench",
			"object":  "chat.completion",
			"created": time.Now().Unix(),
			"model":   "gemini-3.8-flash",
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]string{"role": "assistant", "content": sampleTLDR},
				"finish_reason": "stop",
			}},
			"usage": map[string]int{"prompt_tokens": 300, "completion_tokens": 40, "total_tokens": 340},
		})
	})

	// Web metadata pages (bioRxiv/medRxiv HTML & arXiv HTML)
	mux.HandleFunc("/content/", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&st.AffiliationHits, 1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta name="citation_author_institution" content="Stanford University" /><meta name="citation_author_institution" content="ETH Zurich" /></head><body></body></html>`))
	})
	mux.HandleFunc("/arxiv-html/", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&st.AffiliationHits, 1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><span class="ltx_contact ltx_role_affiliation">MIT</span></body></html>`))
	})
	mux.HandleFunc("/openalex", func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&st.AffiliationHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"authorships":[{"institutions":[{"display_name":"Harvard Medical School"}]}]}]}`))
	})

	log.Printf("mockserver listening http=%s smtp=%s (zotero=%d biorxiv=%d arxiv=%d dims=%d)",
		*httpAddr, *smtpAddr, *zoteroItems, *biorxivPapers, *arxivPapers, *embedDims)

	srv := &http.Server{
		Addr:              *httpAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

func serveSMTP(ln net.Listener, count *int64) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			r := bufio.NewReader(c)
			w := bufio.NewWriter(c)
			send := func(line string) {
				_, _ = w.WriteString(line + "\r\n")
				_ = w.Flush()
			}
			send("220 bench.smtp ready")
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				upper := strings.ToUpper(strings.TrimRight(line, "\r\n"))
				switch {
				case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
					send("250-bench.smtp")
					send("250 8BITMIME")
				case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"):
					send("250 OK")
				case upper == "DATA":
					send("354 End data with <CR><LF>.<CR><LF>")
					for {
						dLine, err := r.ReadString('\n')
						if err != nil {
							return
						}
						if dLine == ".\r\n" || dLine == ".\n" {
							break
						}
					}
					atomic.AddInt64(count, 1)
					send("250 OK")
				case upper == "QUIT":
					send("221 Bye")
					return
				default:
					send("250 OK")
				}
			}
		}(conn)
	}
}
