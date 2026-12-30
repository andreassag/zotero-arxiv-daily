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
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/config"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/debugtools"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

// RxivOption configures an RxivRetriever.
type RxivOption func(*RxivRetriever)

// WithRxivHTTPClient overrides the HTTP client used for bioRxiv/medRxiv requests.
func WithRxivHTTPClient(c *http.Client) RxivOption {
	return func(r *RxivRetriever) {
		if c != nil {
			r.httpClient = c
		}
	}
}

// WithRxivBaseURL overrides the REST API details base URL.
func WithRxivBaseURL(baseURL string) RxivOption {
	return func(r *RxivRetriever) {
		r.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithRxivRSSBaseURL overrides the RSS fallback URL.
func WithRxivRSSBaseURL(rssBaseURL string) RxivOption {
	return func(r *RxivRetriever) {
		r.rssBaseURL = rssBaseURL
	}
}

// WithRxivContentBaseURL overrides the web/PDF content URL prefix.
func WithRxivContentBaseURL(contentBaseURL string) RxivOption {
	return func(r *RxivRetriever) {
		r.contentBaseURL = strings.TrimRight(contentBaseURL, "/")
	}
}

// WithRxivNowFunc overrides time.Now for deterministic tests.
func WithRxivNowFunc(fn func() time.Time) RxivOption {
	return func(r *RxivRetriever) {
		if fn != nil {
			r.nowFunc = fn
		}
	}
}

// RxivRetriever fetches papers for a rolling lookback window from bioRxiv or medRxiv
// using paginated REST API calls with an RSS fallback.
type RxivRetriever struct {
	httpClient     *http.Client
	server         string // "biorxiv" or "medrxiv"
	categories     []string
	lookbackDays   int
	baseURL        string
	rssBaseURL     string
	contentBaseURL string
	nowFunc        func() time.Time
}

// NewRxiv creates a unified retriever for either "biorxiv" or "medrxiv".
func NewRxiv(server string, categories []string, lookbackDays int, opts ...RxivOption) *RxivRetriever {
	if lookbackDays < 1 {
		lookbackDays = 7
	}
	rssURL := config.BiorxivRSSBaseURL()
	if server == "medrxiv" {
		rssURL = config.MedrxivRSSBaseURL()
	}
	r := &RxivRetriever{
		httpClient:     &http.Client{Timeout: 30 * time.Second},
		server:         server,
		categories:     categories,
		lookbackDays:   lookbackDays,
		baseURL:        strings.TrimRight(config.BiorxivAPIBaseURL(), "/"),
		rssBaseURL:     rssURL,
		contentBaseURL: strings.TrimRight(config.RxivContentBaseURL(server), "/"),
		nowFunc:        time.Now,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// flexInt decodes JSON fields that bioRxiv returns inconsistently as either int or string.
type flexInt int

func (fi *flexInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*fi = 0
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) && strings.HasSuffix(trimmed, `"`) {
		unquoted, err := strconv.Unquote(trimmed)
		if err != nil {
			return err
		}
		if unquoted == "" {
			*fi = 0
			return nil
		}
		n, err := strconv.Atoi(unquoted)
		if err != nil {
			return err
		}
		*fi = flexInt(n)
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	*fi = flexInt(n)
	return nil
}

type rxivMessage struct {
	Status string  `json:"status"`
	Total  flexInt `json:"total"`
	Count  flexInt `json:"count"`
}

type rxivCollectionItem struct {
	DOI      string `json:"doi"`
	Title    string `json:"title"`
	Authors  string `json:"authors"`
	Abstract string `json:"abstract"`
	Date     string `json:"date"`
	Category string `json:"category"`
	Version  string `json:"version"`
}

type rxivAPIResponse struct {
	Messages   []rxivMessage        `json:"messages"`
	Collection []rxivCollectionItem `json:"collection"`
}

type rxivRSSItem struct {
	About       string `xml:"about,attr"`
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	Creator     string `xml:"creator"`
	Date        string `xml:"date"`
	Identifier  string `xml:"identifier"`
}

type rxivRSSFeed struct {
	XMLName xml.Name      `xml:"RDF"`
	Items   []rxivRSSItem `xml:"item"`
}

// RetrievePapers fetches preprints from the REST API date-range endpoint, falling back to RSS on error/outage.
func (r *RxivRetriever) RetrievePapers(ctx context.Context) ([]model.Paper, error) {
	if len(r.categories) == 0 {
		return nil, fmt.Errorf("no categories specified for %s retriever", r.server)
	}

	papers, err := r.fetchFromAPI(ctx)
	if err == nil {
		return debugtools.CapPapers(papers), nil
	}

	slog.Warn("Failed to fetch papers from REST API, falling back to RSS feed", "server", r.server, "error", err)

	rssPapers, rssErr := r.fetchFromRSS(ctx)
	if rssErr != nil {
		return nil, fmt.Errorf("both API and RSS fallback failed for %s: api error: %w; rss error: %v", r.server, err, rssErr)
	}
	return debugtools.CapPapers(rssPapers), nil
}

func (r *RxivRetriever) fetchFromAPI(ctx context.Context) ([]model.Paper, error) {
	catMap := make(map[string]bool, len(r.categories))
	for _, cat := range r.categories {
		if trimmed := strings.ToLower(strings.TrimSpace(cat)); trimmed != "" {
			catMap[trimmed] = true
		}
	}

	end := r.nowFunc().UTC()
	start := end.AddDate(0, 0, -r.lookbackDays)
	startStr := start.Format("2006-01-02")
	endStr := end.Format("2006-01-02")

	cursor := 0
	var matched []rxivCollectionItem
	doiIndex := make(map[string]int)

	for {
		endpoint := fmt.Sprintf("%s/%s/%s/%s/%d/json", r.baseURL, r.server, startStr, endStr, cursor)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to create API request: %w", err)
		}

		resp, err := r.httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("API request failed: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("API returned non-200 status code: %d", resp.StatusCode)
		}

		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to read API response body: %w", err)
		}
		if len(bodyBytes) == 0 {
			return nil, fmt.Errorf("API returned empty body")
		}

		var apiResp rxivAPIResponse
		if err := json.Unmarshal(bodyBytes, &apiResp); err != nil {
			return nil, fmt.Errorf("failed to parse API response JSON: %w", err)
		}

		var total int
		if len(apiResp.Messages) > 0 {
			msg := apiResp.Messages[0]
			total = int(msg.Total)
			if msg.Status != "" && msg.Status != "ok" {
				if strings.EqualFold(msg.Status, "no posts found") && cursor == 0 {
					return nil, nil
				}
				return nil, fmt.Errorf("API returned status message: %s", msg.Status)
			}
		}

		if len(apiResp.Collection) == 0 {
			if cursor == 0 && total == 0 {
				return nil, fmt.Errorf("API returned empty collection")
			}
			break
		}

		for _, item := range apiResp.Collection {
			if !catMap[strings.ToLower(strings.TrimSpace(item.Category))] {
				continue
			}

			key := strings.TrimSpace(item.DOI)
			if key == "" {
				matched = append(matched, item)
				continue
			}

			if idx, exists := doiIndex[key]; exists {
				if parseVersion(item.Version) >= parseVersion(matched[idx].Version) {
					matched[idx] = item
				}
				continue
			}
			doiIndex[key] = len(matched)
			matched = append(matched, item)
		}

		cursor += len(apiResp.Collection)
		if total > 0 && cursor >= total {
			break
		}
	}

	papers := make([]model.Paper, 0, len(matched))
	for _, item := range matched {
		pageURL := fmt.Sprintf("%s/%s", r.contentBaseURL, item.DOI)
		pdfURL := fmt.Sprintf("%s/%s.full.pdf", r.contentBaseURL, item.DOI)
		if item.Version != "" {
			pageURL = fmt.Sprintf("%s/%sv%s", r.contentBaseURL, item.DOI, item.Version)
			pdfURL = fmt.Sprintf("%s/%sv%s.full.pdf", r.contentBaseURL, item.DOI, item.Version)
		}

		papers = append(papers, model.Paper{
			Source:   r.server,
			Title:    CleanText(item.Title),
			Authors:  ParseAuthors(item.Authors),
			Abstract: CleanText(item.Abstract),
			URL:      pageURL,
			PDFURL:   pdfURL,
		})
	}

	return papers, nil
}

func (r *RxivRetriever) fetchFromRSS(ctx context.Context) ([]model.Paper, error) {
	nowUTC := r.nowFunc().UTC()
	cutoff := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -r.lookbackDays)

	var papers []model.Paper
	seenKeys := make(map[string]bool)

	for _, cat := range r.categories {
		subject := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(cat), " ", "_"))
		reqURL := r.rssBaseURL
		if strings.Contains(reqURL, "?") {
			reqURL = fmt.Sprintf("%s&subject=%s", reqURL, url.QueryEscape(subject))
		} else {
			reqURL = fmt.Sprintf("%s?subject=%s", reqURL, url.QueryEscape(subject))
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to create RSS request for %s: %w", cat, err)
		}

		resp, err := r.httpClient.Do(req)
		if err != nil {
			slog.Warn("Failed to fetch RSS feed for category", "server", r.server, "category", cat, "error", err)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			slog.Warn("RSS feed returned non-200 status", "server", r.server, "category", cat, "status", resp.StatusCode)
			continue
		}

		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		resp.Body.Close()
		if err != nil {
			slog.Warn("Failed to read RSS feed body", "server", r.server, "category", cat, "error", err)
			continue
		}

		var feed rxivRSSFeed
		if err := xml.Unmarshal(bodyBytes, &feed); err != nil {
			slog.Warn("Failed to parse RSS feed XML", "server", r.server, "category", cat, "error", err)
			continue
		}

		for _, itm := range feed.Items {
			parsedDate, ok := ParseDate(itm.Date)
			if !ok || parsedDate.Before(cutoff) {
				continue
			}

			cleanLink := strings.TrimSpace(itm.Link)
			if idx := strings.Index(cleanLink, "?"); idx != -1 {
				cleanLink = cleanLink[:idx]
			}
			key := cleanLink
			if key == "" {
				key = strings.TrimSpace(itm.Identifier)
			}
			if key == "" {
				key = strings.TrimSpace(itm.Title)
			}
			if key == "" || seenKeys[key] {
				continue
			}
			seenKeys[key] = true

			pdfURL := cleanLink
			if pdfURL != "" && !strings.HasSuffix(pdfURL, ".full.pdf") {
				pdfURL += ".full.pdf"
			}

			papers = append(papers, model.Paper{
				Source:   r.server,
				Title:    CleanText(itm.Title),
				Authors:  ParseAuthors(itm.Creator),
				Abstract: CleanText(itm.Description),
				URL:      cleanLink,
				PDFURL:   pdfURL,
			})
		}
	}

	return papers, nil
}

func parseVersion(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0
	}
	return n
}
