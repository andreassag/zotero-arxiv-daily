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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRxivPaginationAndVersionDedup(t *testing.T) {
	fixedNow := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/biorxiv/2026-12-23/2026-12-30/0/json":
			// String-encoded total to test flexInt.
			_, _ = w.Write([]byte(`{
				"messages": [{"status": "ok", "total": "2", "count": "1"}],
				"collection": [
					{
						"doi": "10.1101/2026.12.24.000001",
						"title": "Paper v1",
						"authors": "Smith, J.; Doe, A.",
						"abstract": "Abstract v1",
						"date": "2026-12-24",
						"category": "Bioinformatics",
						"version": "1"
					}
				]
			}`))
		case "/biorxiv/2026-12-23/2026-12-30/1/json":
			// Integer-encoded total, plus a newer version of the same DOI and a filtered category.
			_, _ = w.Write([]byte(`{
				"messages": [{"status": "ok", "total": 3, "count": 2}],
				"collection": [
					{
						"doi": "10.1101/2026.12.24.000001",
						"title": "Paper v2",
						"authors": "Smith, J.; Doe, A.",
						"abstract": "Abstract v2",
						"date": "2026-12-28",
						"category": "Bioinformatics",
						"version": "2"
					},
					{
						"doi": "10.1101/2026.12.25.000002",
						"title": "Wrong Category",
						"authors": "Other, A.",
						"abstract": "Skip me",
						"date": "2026-12-25",
						"category": "Neuroscience",
						"version": "1"
					}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ret := NewRxiv("biorxiv", []string{"bioinformatics"}, 7,
		WithRxivBaseURL(server.URL),
		WithRxivContentBaseURL("https://www.biorxiv.org/content"),
		WithRxivNowFunc(func() time.Time { return fixedNow }),
	)

	papers, err := ret.RetrievePapers(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(papers) != 1 {
		t.Fatalf("expected 1 deduplicated paper, got %d", len(papers))
	}
	if papers[0].Title != "Paper v2" {
		t.Errorf("expected latest version 'Paper v2', got %q", papers[0].Title)
	}
	wantPDF := "https://www.biorxiv.org/content/10.1101/2026.12.24.000001v2.full.pdf"
	if papers[0].PDFURL != wantPDF {
		t.Errorf("PDFURL = %q, want %q", papers[0].PDFURL, wantPDF)
	}
}

func TestRxivRSSFallbackWeeklyWindow(t *testing.T) {
	fixedNow := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK) // empty body outage
	}))
	defer apiServer.Close()

	rssXML := `<?xml version="1.0" encoding="UTF-8"?>
<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/">
  <item rdf:about="https://www.medrxiv.org/content/10.1101/2026.12.29.000001v1?rss=1">
    <title>Recent Paper</title>
    <link>https://www.medrxiv.org/content/10.1101/2026.12.29.000001v1?rss=1</link>
    <description>Within 7 days.</description>
    <dc:creator>Johnson, B.</dc:creator>
    <dc:date>2026-12-29</dc:date>
  </item>
  <item rdf:about="https://www.medrxiv.org/content/10.1101/2026.12.23.000002v1?rss=1">
    <title>Boundary Day Paper</title>
    <link>https://www.medrxiv.org/content/10.1101/2026.12.23.000002v1?rss=1</link>
    <description>Exactly 7 days ago.</description>
    <dc:creator>Lee, C.</dc:creator>
    <dc:date>2026-12-23</dc:date>
  </item>
  <item rdf:about="https://www.medrxiv.org/content/10.1101/2026.12.19.000003v1?rss=1">
    <title>Old Paper</title>
    <link>https://www.medrxiv.org/content/10.1101/2026.12.19.000003v1?rss=1</link>
    <description>Outside 7 days.</description>
    <dc:creator>Old, D.</dc:creator>
    <dc:date>2026-12-19</dc:date>
  </item>
</rdf:RDF>`

	rssServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(rssXML))
	}))
	defer rssServer.Close()

	ret := NewRxiv("medrxiv", []string{"neurology"}, 7,
		WithRxivBaseURL(apiServer.URL),
		WithRxivRSSBaseURL(rssServer.URL),
		WithRxivNowFunc(func() time.Time { return fixedNow }),
	)

	papers, err := ret.RetrievePapers(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(papers) != 2 {
		t.Fatalf("expected 2 papers inside 7-day window, got %d: %+v", len(papers), papers)
	}
	if papers[0].Source != "medrxiv" || !strings.HasSuffix(papers[0].PDFURL, ".full.pdf") {
		t.Errorf("unexpected paper metadata: %+v", papers[0])
	}
}
