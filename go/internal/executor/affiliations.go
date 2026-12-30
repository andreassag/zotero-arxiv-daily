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
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/config"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/llm"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

var (
	metaTagRegex     = regexp.MustCompile(`(?i)<meta\s+([^>]+)>`)
	metaNameRegex    = regexp.MustCompile(`(?i)\bname\s*=\s*["'](?:citation_author_institution|institution|dc\.publisher)["']`)
	metaContentRegex = regexp.MustCompile(`(?i)\bcontent\s*=\s*["']([^"']*)["']`)

	arxivAffiliationRegex = regexp.MustCompile(`(?i)class=["'][^"']*ltx_role_affiliation[^"']*["'][^>]*>(?:<span[^>]*>[^<]*</span>)?([^<]+)`)
	arxivPathRegex        = regexp.MustCompile(`^/(?:abs|pdf|html)/(\d{4}\.\d{4,5}(?:v\d+)?)(?:\.pdf)?$`)
	doiRegex              = regexp.MustCompile(`\b(10\.\d{4,9}/[-._;()/:A-Za-z0-9]+)`)
)

type openAlexInstitution struct {
	DisplayName string `json:"display_name"`
}

type openAlexAuthorship struct {
	Institutions          []openAlexInstitution `json:"institutions"`
	RawAffiliationStrings []string              `json:"raw_affiliation_strings"`
}

type openAlexWork struct {
	Authorships []openAlexAuthorship `json:"authorships"`
}

type openAlexResponse struct {
	Results []openAlexWork `json:"results"`
}

// ExtractAffiliationsFromWeb resolves author affiliations without consuming LLM tokens:
// 1. Paper web page metadata (HighWire Press meta tags or arXiv HTML).
// 2. OpenAlex works API lookup.
func ExtractAffiliationsFromWeb(ctx context.Context, httpClient *http.Client, p *model.Paper) []string {
	if p.URL != "" || p.PDFURL != "" {
		affs, err := extractFromURL(ctx, httpClient, p.URL, p.PDFURL)
		if err == nil && len(affs) > 0 {
			slog.Debug("Extracted affiliations from HTML metadata", "paper", p.Title, "count", len(affs))
			return affs
		}
	}

	if p.Title != "" || p.URL != "" {
		affs, err := extractFromOpenAlex(ctx, httpClient, p.Title, p.URL, config.OpenAlexWorksURL())
		if err == nil && len(affs) > 0 {
			slog.Debug("Extracted affiliations from OpenAlex", "paper", p.Title, "count", len(affs))
			return affs
		}
	}

	return nil
}

// ExtractAffiliations resolves affiliations via web metadata / OpenAlex, falling back to an LLM if provided.
func ExtractAffiliations(ctx context.Context, httpClient *http.Client, llmClient *llm.Client, p *model.Paper, modelName string) []string {
	if affs := ExtractAffiliationsFromWeb(ctx, httpClient, p); len(affs) > 0 {
		return affs
	}

	if llmClient != nil {
		affs, err := llmClient.ExtractAffiliations(ctx, p.Title, p.Authors, p.Abstract, modelName)
		if err != nil {
			slog.Warn("Failed to extract affiliations with LLM", "paper", p.Title, "error", err)
		} else if len(affs) > 0 {
			slog.Debug("Extracted affiliations via LLM", "paper", p.Title, "count", len(affs))
			return affs
		}
	}

	return nil
}

func extractFromURL(ctx context.Context, httpClient *http.Client, pageURL, pdfURL string) ([]string, error) {
	targetURL := pageURL
	if targetURL == "" {
		targetURL = pdfURL
	}
	if targetURL == "" {
		return nil, fmt.Errorf("empty URL")
	}

	targetURL = strings.TrimSuffix(targetURL, ".full.pdf")
	targetURL = strings.TrimSuffix(targetURL, ".pdf")

	if u, err := url.Parse(targetURL); err == nil {
		host := strings.ToLower(u.Hostname())
		if host == "arxiv.org" || host == "export.arxiv.org" {
			cleanPath := strings.TrimSuffix(u.Path, ".pdf")
			if m := arxivPathRegex.FindStringSubmatch(cleanPath); len(m) > 1 {
				arxivHTMLURL := fmt.Sprintf("%s/%s", strings.TrimRight(config.ArxivHTMLBaseURL(), "/"), m[1])
				affs, err := fetchAndParse(ctx, httpClient, arxivHTMLURL, parseArxivHTML)
				if err == nil && len(affs) > 0 {
					return affs, nil
				}
			}
		}
	}

	return fetchAndParse(ctx, httpClient, targetURL, parseMetaInstitutions)
}

func extractFromOpenAlex(ctx context.Context, httpClient *http.Client, title, paperURL, baseEndpoint string) ([]string, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}

	endpoint := baseEndpoint
	if endpoint == "" {
		endpoint = config.OpenAlexWorksURL()
	}

	var reqURL string
	if m := doiRegex.FindStringSubmatch(paperURL); len(m) > 1 {
		reqURL = fmt.Sprintf("%s?filter=doi:%s", endpoint, url.QueryEscape(m[1]))
	} else if title != "" {
		reqURL = fmt.Sprintf("%s?search=%s&per-page=1", endpoint, url.QueryEscape(title))
	} else {
		return nil, fmt.Errorf("no title or DOI available for OpenAlex lookup")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Zotero-Weekly-Digest/1.0 (mailto:digest@zotero-weekly.local)")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openalex status %d", resp.StatusCode)
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, err
	}

	var oaResp openAlexResponse
	if err := json.Unmarshal(bodyBytes, &oaResp); err != nil {
		return nil, err
	}
	if len(oaResp.Results) == 0 {
		return nil, nil
	}

	var raw []string
	for _, authorship := range oaResp.Results[0].Authorships {
		for _, inst := range authorship.Institutions {
			if strings.TrimSpace(inst.DisplayName) != "" {
				raw = append(raw, inst.DisplayName)
			}
		}
		if len(authorship.Institutions) == 0 {
			for _, affStr := range authorship.RawAffiliationStrings {
				if strings.TrimSpace(affStr) != "" {
					raw = append(raw, affStr)
				}
			}
		}
	}

	return cleanAndDeduplicate(raw), nil
}

func fetchAndParse(ctx context.Context, httpClient *http.Client, targetURL string, parser func(string) []string) ([]string, error) {
	u, err := url.Parse(targetURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid or non-http/https URL: %s", targetURL)
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status code %d", resp.StatusCode)
	}

	// Read only the first 128 KB, covering the HTML <head> meta tags.
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 131072))
	if err != nil {
		return nil, err
	}

	return parser(string(bodyBytes)), nil
}

func parseMetaInstitutions(htmlContent string) []string {
	var raw []string
	for _, tag := range metaTagRegex.FindAllStringSubmatch(htmlContent, -1) {
		attrs := tag[1]
		if metaNameRegex.MatchString(attrs) {
			if m := metaContentRegex.FindStringSubmatch(attrs); len(m) > 1 && strings.TrimSpace(m[1]) != "" {
				raw = append(raw, m[1])
			}
		}
	}
	return cleanAndDeduplicate(raw)
}

func parseArxivHTML(htmlContent string) []string {
	var raw []string
	for _, m := range arxivAffiliationRegex.FindAllStringSubmatch(htmlContent, -1) {
		if len(m) > 1 && strings.TrimSpace(m[1]) != "" {
			raw = append(raw, m[1])
		}
	}
	return cleanAndDeduplicate(raw)
}

func cleanAndDeduplicate(raw []string) []string {
	seen := make(map[string]bool)
	var result []string

	for _, item := range raw {
		unescaped := html.UnescapeString(item)
		for _, part := range strings.Split(unescaped, ";") {
			cleaned := strings.Trim(strings.TrimSpace(part), " \t\r\n;,.")
			if cleaned == "" {
				continue
			}
			key := strings.ToLower(cleaned)
			if !seen[key] {
				seen[key] = true
				result = append(result, cleaned)
			}
		}
	}

	return result
}
