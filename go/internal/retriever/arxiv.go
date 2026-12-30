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

package retriever

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/config"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/debugtools"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

const (
	arxivPageSize   = 200
	arxivMaxResults = 30000
	arxivMaxRetries = 5
	arxivDateFmtGMT = "200601021504"
)

var arxivVersionSuffixRegex = regexp.MustCompile(`v\d+$`)

// ArxivOption configures an ArxivRetriever.
type ArxivOption func(*ArxivRetriever)

// WithArxivHTTPClient overrides the HTTP client used for arXiv API requests.
func WithArxivHTTPClient(c *http.Client) ArxivOption {
	return func(r *ArxivRetriever) {
		if c != nil {
			r.httpClient = c
		}
	}
}

// WithArxivBaseURL overrides the arXiv Export API query URL.
func WithArxivBaseURL(baseURL string) ArxivOption {
	return func(r *ArxivRetriever) {
		r.baseURL = baseURL
	}
}

// WithArxivBackoff overrides the linear backoff base duration for retries.
func WithArxivBackoff(backoff time.Duration) ArxivOption {
	return func(r *ArxivRetriever) {
		r.backoff = backoff
	}
}

// WithArxivPageDelay overrides the etiquette delay between paginated requests.
func WithArxivPageDelay(delay time.Duration) ArxivOption {
	return func(r *ArxivRetriever) {
		r.pageDelay = delay
	}
}

// WithArxivNowFunc overrides time.Now for deterministic tests.
func WithArxivNowFunc(fn func() time.Time) ArxivOption {
	return func(r *ArxivRetriever) {
		if fn != nil {
			r.nowFunc = fn
		}
	}
}

// ArxivRetriever fetches papers submitted within a rolling lookback window via the arXiv Export API.
type ArxivRetriever struct {
	httpClient       *http.Client
	baseURL          string
	categories       []string
	includeCrossList bool
	lookbackDays     int
	backoff          time.Duration
	pageDelay        time.Duration
	nowFunc          func() time.Time
}

// NewArxiv creates a new ArxivRetriever.
func NewArxiv(categories []string, includeCrossList bool, lookbackDays int, opts ...ArxivOption) *ArxivRetriever {
	if lookbackDays < 1 {
		lookbackDays = 7
	}
	r := &ArxivRetriever{
		httpClient:       &http.Client{Timeout: 30 * time.Second},
		baseURL:          config.ArxivAPIBaseURL(),
		categories:       categories,
		includeCrossList: includeCrossList,
		lookbackDays:     lookbackDays,
		backoff:          30 * time.Second,
		pageDelay:        config.ArxivPageDelay(),
		nowFunc:          time.Now,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

type xmlArxivCategory struct {
	Term string `xml:"term,attr"`
}

type xmlAPIAuthor struct {
	Name string `xml:"name"`
}

type xmlAPILink struct {
	Href  string `xml:"href,attr"`
	Rel   string `xml:"rel,attr"`
	Title string `xml:"title,attr"`
	Type  string `xml:"type,attr"`
}

type xmlAPIEntry struct {
	ID              string           `xml:"id"`
	Title           string           `xml:"title"`
	Summary         string           `xml:"summary"`
	Authors         []xmlAPIAuthor   `xml:"author"`
	Links           []xmlAPILink     `xml:"link"`
	PrimaryCategory xmlArxivCategory `xml:"http://arxiv.org/schemas/atom primary_category"`
}

type xmlAPIFeed struct {
	XMLName      xml.Name      `xml:"feed"`
	TotalResults int           `xml:"http://a9.com/-/spec/opensearch/1.1/ totalResults"`
	Entries      []xmlAPIEntry `xml:"entry"`
}

// RetrievePapers fetches all matching arXiv papers submitted during the configured lookback window.
func (r *ArxivRetriever) RetrievePapers(ctx context.Context) ([]model.Paper, error) {
	if len(r.categories) == 0 {
		return nil, fmt.Errorf("no categories specified for arxiv retriever")
	}

	catSet := make(map[string]bool, len(r.categories))
	catClauses := make([]string, 0, len(r.categories))
	for _, cat := range r.categories {
		trimmed := strings.TrimSpace(cat)
		if trimmed == "" {
			continue
		}
		catSet[strings.ToLower(trimmed)] = true
		catClauses = append(catClauses, "cat:"+url.QueryEscape(trimmed))
	}
	if len(catClauses) == 0 {
		return nil, fmt.Errorf("no categories specified for arxiv retriever")
	}

	catExpr := catClauses[0]
	if len(catClauses) > 1 {
		catExpr = "(" + strings.Join(catClauses, "+OR+") + ")"
	}

	end := r.nowFunc().UTC()
	start := end.AddDate(0, 0, -r.lookbackDays)
	dateExpr := fmt.Sprintf("submittedDate:[%s+TO+%s]", start.Format(arxivDateFmtGMT), end.Format(arxivDateFmtGMT))
	searchQuery := catExpr + "+AND+" + dateExpr

	var papers []model.Paper
	seenIDs := make(map[string]bool)
	offset := 0

	for offset < arxivMaxResults {
		apiURL := fmt.Sprintf(
			"%s?search_query=%s&sortBy=submittedDate&sortOrder=descending&start=%d&max_results=%d",
			r.baseURL, searchQuery, offset, arxivPageSize,
		)

		feed, err := r.fetchPageWithRetry(ctx, apiURL)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch arXiv page at offset %d: %w", offset, err)
		}

		if len(feed.Entries) == 0 {
			break
		}

		for _, entry := range feed.Entries {
			if !r.includeCrossList {
				primary := strings.ToLower(strings.TrimSpace(entry.PrimaryCategory.Term))
				if primary != "" && !catSet[primary] {
					continue
				}
			}

			normID := normalizeArxivID(entry.ID)
			if normID != "" {
				if seenIDs[normID] {
					continue
				}
				seenIDs[normID] = true
			}

			authors := make([]string, 0, len(entry.Authors))
			for _, a := range entry.Authors {
				if name := strings.TrimSpace(a.Name); name != "" {
					authors = append(authors, name)
				}
			}

			pdfURL := ""
			for _, link := range entry.Links {
				if link.Title == "pdf" || link.Type == "application/pdf" {
					pdfURL = link.Href
					break
				}
			}
			if pdfURL == "" {
				if parts := strings.Split(entry.ID, "/abs/"); len(parts) == 2 {
					pdfURL = "https://arxiv.org/pdf/" + parts[1]
				}
			}

			papers = append(papers, model.Paper{
				Source:   "arxiv",
				Title:    CleanText(entry.Title),
				Authors:  authors,
				Abstract: CleanText(entry.Summary),
				URL:      entry.ID,
				PDFURL:   pdfURL,
			})
		}

		offset += len(feed.Entries)
		if len(feed.Entries) < arxivPageSize {
			break
		}
		if feed.TotalResults > 0 && offset >= feed.TotalResults {
			break
		}

		if r.pageDelay > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(r.pageDelay):
			}
		}
	}

	return debugtools.CapPapers(papers), nil
}

func (r *ArxivRetriever) fetchPageWithRetry(ctx context.Context, apiURL string) (*xmlAPIFeed, error) {
	var resp *http.Response
	var lastErr error

	backoff := r.backoff
	if backoff <= 0 {
		backoff = 30 * time.Second
	}

	for attempt := 0; attempt < arxivMaxRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to create API request: %w", err)
		}

		resp, err = r.httpClient.Do(req)
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				lastErr = nil
				break
			}
			resp.Body.Close()
			lastErr = fmt.Errorf("API request failed with status: %d", resp.StatusCode)
			if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
				return nil, lastErr
			}
		} else {
			lastErr = fmt.Errorf("API request failed: %w", err)
		}

		if attempt < arxivMaxRetries-1 {
			wait := backoff * time.Duration(attempt+1)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
	}

	if lastErr != nil || resp == nil || resp.StatusCode != http.StatusOK {
		if lastErr != nil {
			return nil, fmt.Errorf("API request failed after %d attempts: %w", arxivMaxRetries, lastErr)
		}
		return nil, fmt.Errorf("API request failed after %d attempts", arxivMaxRetries)
	}
	defer resp.Body.Close()

	var feed xmlAPIFeed
	if err := xml.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&feed); err != nil {
		return nil, fmt.Errorf("failed to decode API XML: %w", err)
	}
	return &feed, nil
}

func normalizeArxivID(rawID string) string {
	id := strings.TrimSpace(rawID)
	if idx := strings.Index(id, "/abs/"); idx != -1 {
		id = id[idx+len("/abs/"):]
	}
	id = strings.TrimPrefix(id, "oai:arXiv.org:")
	return arxivVersionSuffixRegex.ReplaceAllString(id, "")
}
