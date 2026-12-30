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

package executor

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/config"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/debugtools"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/email"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/llm"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/ratelimit"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/reranker"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/retriever"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/zotero"
)

const affiliationWorkers = 6

// Executor orchestrates Zotero sync, preprint retrieval, reranking, summarization, and email delivery.
type Executor struct {
	cfg           *config.Config
	httpClient    *http.Client
	affHTTPClient *http.Client
	llmClient     *llm.Client
	zotClient     *zotero.Client
	reranker      *reranker.Reranker
	includeRegs   []*regexp.Regexp
	ignoreRegs    []*regexp.Regexp
}

// New constructs an Executor sharing a pooled HTTP transport across clients.
func New(cfg *config.Config) (*Executor, error) {
	transport := &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     60 * time.Second,
	}
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
	}
	affHTTPClient := &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
	}
	llmHTTPClient := &http.Client{
		Transport: transport,
		Timeout:   120 * time.Second,
	}

	llmOpts := []llm.Option{llm.WithHTTPClient(llmHTTPClient)}
	if cfg.LLM.RateLimit.RPM > 0 || cfg.LLM.RateLimit.TPM > 0 || cfg.LLM.RateLimit.RPD > 0 {
		llmLimiter := ratelimit.New("LLM", ratelimit.Config{
			RPM: cfg.LLM.RateLimit.RPM,
			TPM: cfg.LLM.RateLimit.TPM,
			RPD: cfg.LLM.RateLimit.RPD,
		})
		llmOpts = append(llmOpts, llm.WithRateLimiter(llmLimiter))
	}
	baseURL := config.GeminiBaseURL()
	llmClient := llm.NewClient(cfg.LLM.APIKey, baseURL, llmOpts...)

	rerankOpts := []llm.Option{llm.WithHTTPClient(llmHTTPClient)}
	if cfg.Reranker.RateLimit.RPM > 0 || cfg.Reranker.RateLimit.TPM > 0 || cfg.Reranker.RateLimit.RPD > 0 {
		rerankLimiter := ratelimit.New("Reranker", ratelimit.Config{
			RPM: cfg.Reranker.RateLimit.RPM,
			TPM: cfg.Reranker.RateLimit.TPM,
			RPD: cfg.Reranker.RateLimit.RPD,
		})
		rerankOpts = append(rerankOpts, llm.WithRateLimiter(rerankLimiter))
	}
	rerankLLM := llm.NewClient(cfg.Reranker.APIKey, baseURL, rerankOpts...)

	zotClient := zotero.NewClient(cfg.Zotero.UserID, cfg.Zotero.APIKey, zotero.WithHTTPClient(httpClient))
	ranker := reranker.New(rerankLLM, cfg.Reranker.Model, cfg.Reranker.BatchSize)

	includeRegs, err := compileGlobs(cfg.Zotero.IncludePath)
	if err != nil {
		return nil, fmt.Errorf("failed to compile include path patterns: %w", err)
	}
	ignoreRegs, err := compileGlobs(cfg.Zotero.IgnorePath)
	if err != nil {
		return nil, fmt.Errorf("failed to compile ignore path patterns: %w", err)
	}

	return &Executor{
		cfg:           cfg,
		httpClient:    httpClient,
		affHTTPClient: affHTTPClient,
		llmClient:     llmClient,
		zotClient:     zotClient,
		reranker:      ranker,
		includeRegs:   includeRegs,
		ignoreRegs:    ignoreRegs,
	}, nil
}

func compileGlobs(patterns []string) ([]*regexp.Regexp, error) {
	var regs []*regexp.Regexp
	for _, pat := range patterns {
		if pat == "" {
			continue
		}
		escaped := regexp.QuoteMeta(pat)
		r := strings.ReplaceAll(escaped, "\\*\\*", ".*")
		r = strings.ReplaceAll(r, "\\*", "[^/]*")
		r = strings.ReplaceAll(r, "\\?", "[^/]")
		reg, err := regexp.Compile("^" + r + "$")
		if err != nil {
			return nil, fmt.Errorf("invalid pattern %q: %w", pat, err)
		}
		regs = append(regs, reg)
	}
	return regs, nil
}

// Run executes the full weekly digest workflow.
func (e *Executor) Run(ctx context.Context) error {
	slog.Info("Starting workflow run", "lookback_days", e.cfg.Executor.LookbackDays, "sources", e.cfg.Executor.Sources)

	// 1. Fetch Zotero corpus
	rawCorpus, err := e.zotClient.FetchCorpus(ctx)
	if err != nil {
		return fmt.Errorf("zotero fetch failed: %w", err)
	}

	// 2. Filter Zotero corpus by collection globs
	corpus := e.filterCorpus(rawCorpus)
	slog.Info("Filtered Zotero corpus", "fetched_count", len(rawCorpus), "filtered_count", len(corpus))

	if len(corpus) == 0 {
		slog.Warn("No Zotero papers found matching collection criteria. Cannot compute relevance scores.")
		if e.cfg.Executor.SendEmpty {
			return e.handleEmailSending(nil)
		}
		return nil
	}

	// 3. Retrieve papers from all configured sources in parallel
	var allPapers []model.Paper
	var papersMu sync.Mutex
	var wg sync.WaitGroup
	errs := make(chan error, len(e.cfg.Executor.Sources))

	for _, source := range e.cfg.Executor.Sources {
		wg.Add(1)
		go func(src string) {
			defer wg.Done()
			slog.Info("Starting paper retrieval", "source", src)

			ret, err := retriever.New(src, e.cfg, e.httpClient)
			if err != nil {
				errs <- fmt.Errorf("failed to create retriever %s: %w", src, err)
				return
			}

			papers, err := ret.RetrievePapers(ctx)
			if err != nil {
				errs <- fmt.Errorf("retrieval failed for %s: %w", src, err)
				return
			}

			papersMu.Lock()
			allPapers = append(allPapers, papers...)
			papersMu.Unlock()

			slog.Info("Completed paper retrieval", "source", src, "retrieved_count", len(papers))
		}(source)
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			return err
		}
	}

	slog.Info("Retrieved all papers", "total_count", len(allPapers))

	// 4. Rerank candidates using streaming weighted centroid
	var rankedPapers []model.Paper
	if len(allPapers) > 0 {
		slog.Info("Reranking papers against Zotero library...")
		rankedPapers, err = e.reranker.Rerank(ctx, allPapers, corpus)
		if err != nil {
			return fmt.Errorf("reranking failed: %w", err)
		}

		maxNum := e.cfg.Executor.MaxPaperNum
		if maxNum > 0 && len(rankedPapers) > maxNum {
			rankedPapers = rankedPapers[:maxNum]
		}

		// 5a. Resolve web/OpenAlex affiliations concurrently in a bounded worker pool
		//     while the main goroutine generates rate-limited LLM TL;DRs in rank order.
		webAffs := make([][]string, len(rankedPapers))
		affDone := make(chan struct{})
		go func() {
			defer close(affDone)
			e.resolveWebAffiliations(ctx, rankedPapers, webAffs)
		}()

		// 5b. Generate TL;DRs in rank order so top papers consume LLM quota first.
		slog.Info("Generating TL;DRs and resolving affiliations...", "paper_count", len(rankedPapers))
		llmDisabled := false
		for i := range rankedPapers {
			if ctx.Err() != nil {
				slog.Warn("Context canceled, skipping remaining LLM operations", "error", ctx.Err())
				llmDisabled = true
				rankedPapers[i].TLDR = rankedPapers[i].Abstract
				continue
			}

			if llmDisabled {
				rankedPapers[i].TLDR = rankedPapers[i].Abstract
				continue
			}

			tldr, err := e.llmClient.GenerateTLDR(
				ctx,
				rankedPapers[i].Title,
				rankedPapers[i].Abstract,
				e.cfg.LLM.Language,
				e.cfg.LLM.Model,
				e.cfg.LLM.MaxTokens,
			)
			if err != nil {
				slog.Warn("Failed to generate TL;DR, falling back to abstract", "paper", rankedPapers[i].Title, "error", err)
				rankedPapers[i].TLDR = rankedPapers[i].Abstract
				if isQuotaExhausted(err) || ctx.Err() != nil {
					slog.Warn("LLM rate limit or quota exhausted, disabling further LLM calls for this run")
					llmDisabled = true
				}
			} else {
				rankedPapers[i].TLDR = tldr
			}
		}

		// Wait for web affiliation lookups, then run LLM affiliation fallback where still empty.
		<-affDone
		for i := range rankedPapers {
			if len(webAffs[i]) > 0 {
				rankedPapers[i].Affiliations = webAffs[i]
				continue
			}
			if llmDisabled || ctx.Err() != nil {
				continue
			}
			affs, err := e.llmClient.ExtractAffiliations(
				ctx,
				rankedPapers[i].Title,
				rankedPapers[i].Authors,
				rankedPapers[i].Abstract,
				e.cfg.LLM.Model,
			)
			if err != nil {
				slog.Warn("Failed to extract affiliations with LLM", "paper", rankedPapers[i].Title, "error", err)
				if isQuotaExhausted(err) || ctx.Err() != nil {
					llmDisabled = true
				}
			} else if len(affs) > 0 {
				rankedPapers[i].Affiliations = affs
			}
		}
	}

	// 6. Render and deliver email digest
	return e.handleEmailSending(rankedPapers)
}

func (e *Executor) resolveWebAffiliations(ctx context.Context, papers []model.Paper, out [][]string) {
	if len(papers) == 0 {
		return
	}
	workers := affiliationWorkers
	if len(papers) < workers {
		workers = len(papers)
	}

	jobs := make(chan int, len(papers))
	for i := range papers {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				// Read immutable URL/Title fields without racing with main goroutine's TLDR writes.
				p := model.Paper{
					Title:  papers[idx].Title,
					URL:    papers[idx].URL,
					PDFURL: papers[idx].PDFURL,
				}
				out[idx] = ExtractAffiliationsFromWeb(ctx, e.affHTTPClient, &p)
			}
		}()
	}
	wg.Wait()
}

func isQuotaExhausted(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "daily request limit") || strings.Contains(msg, "RPD")
}

func (e *Executor) filterCorpus(corpus []model.CorpusPaper) []model.CorpusPaper {
	if len(e.includeRegs) == 0 && len(e.ignoreRegs) == 0 {
		return corpus
	}

	var filtered []model.CorpusPaper
	for _, p := range corpus {
		matchInclude := len(e.includeRegs) == 0
		if len(e.includeRegs) > 0 {
			for _, path := range p.Paths {
				for _, reg := range e.includeRegs {
					if reg.MatchString(path) {
						matchInclude = true
						break
					}
				}
				if matchInclude {
					break
				}
			}
		}

		matchIgnore := false
		if len(e.ignoreRegs) > 0 {
			for _, path := range p.Paths {
				for _, reg := range e.ignoreRegs {
					if reg.MatchString(path) {
						matchIgnore = true
						break
					}
				}
				if matchIgnore {
					break
				}
			}
		}

		if matchInclude && !matchIgnore {
			filtered = append(filtered, p)
		}
	}
	return filtered
}

func (e *Executor) handleEmailSending(papers []model.Paper) error {
	endDate := time.Now().UTC()
	startDate := endDate.AddDate(0, 0, -e.cfg.Executor.LookbackDays)

	emailHTML := email.RenderEmail(papers, startDate, endDate)

	// No-op in production builds; writes HTML file when compiled with -tags debug.
	debugtools.SaveEmail(emailHTML)

	if len(papers) == 0 && !e.cfg.Executor.SendEmpty {
		slog.Info("No new papers to send, skipping email dispatch.")
		return nil
	}

	if debugtools.SuppressEmail() {
		slog.Info("Email dispatch suppressed by debug configuration.")
		return nil
	}

	slog.Info("Dispatching weekly email digest...")
	if err := email.SendEmail(e.cfg.Email, emailHTML, startDate, endDate); err != nil {
		return fmt.Errorf("email delivery failed: %w", err)
	}

	slog.Info("Email sent successfully!")
	return nil
}
