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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func buildArxivFeed(total int, entries ...string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"
      xmlns:opensearch="http://a9.com/-/spec/opensearch/1.1/"
      xmlns:arxiv="http://arxiv.org/schemas/atom">
  <opensearch:totalResults>%d</opensearch:totalResults>
  %s
</feed>`, total, strings.Join(entries, "\n"))
}

func arxivEntry(id, primaryCat, title, summary, author string) string {
	return fmt.Sprintf(`<entry>
    <id>http://arxiv.org/abs/%s</id>
    <title>%s</title>
    <summary>%s</summary>
    <author><name>%s</name></author>
    <arxiv:primary_category term="%s"/>
    <link title="pdf" href="http://arxiv.org/pdf/%s" rel="related" type="application/pdf"/>
  </entry>`, id, title, summary, author, primaryCat, id)
}

func TestArxivRetrievePapersWeeklyQueryAndCrossList(t *testing.T) {
	fixedNow := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	var capturedRawQuery string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/atom+xml")
		feed := buildArxivFeed(3,
			arxivEntry("2612.00001v1", "cs.AI", "Primary AI", "Abs 1", "Author A"),
			arxivEntry("2612.00001v2", "cs.AI", "Primary AI v2", "Abs 1 v2", "Author A"), // duplicate base ID
			arxivEntry("2612.00002v1", "cs.CV", "Cross Listed", "Abs 2", "Author B"),
		)
		_, _ = w.Write([]byte(feed))
	}))
	defer server.Close()

	// Without cross-list: should keep only cs.AI and deduplicate v1/v2.
	ret := NewArxiv([]string{"cs.AI", "cs.LG"}, false, 7,
		WithArxivBaseURL(server.URL),
		WithArxivPageDelay(0),
		WithArxivNowFunc(func() time.Time { return fixedNow }),
	)
	papers, err := ret.RetrievePapers(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(capturedRawQuery, "submittedDate:[202612231200+TO+202612301200]") {
		t.Errorf("unexpected raw query date range: %s", capturedRawQuery)
	}
	if !strings.Contains(capturedRawQuery, "(cat:cs.AI+OR+cat:cs.LG)+AND+submittedDate:") {
		t.Errorf("unexpected raw query category expression: %s", capturedRawQuery)
	}
	if len(papers) != 1 || papers[0].Title != "Primary AI" {
		t.Errorf("expected 1 deduplicated primary paper, got %+v", papers)
	}

	// With cross-list: should include cs.CV as well.
	retCross := NewArxiv([]string{"cs.AI", "cs.LG"}, true, 7,
		WithArxivBaseURL(server.URL),
		WithArxivPageDelay(0),
		WithArxivNowFunc(func() time.Time { return fixedNow }),
	)
	papersCross, err := retCross.RetrievePapers(context.Background())
	if err != nil {
		t.Fatalf("unexpected error with cross-list: %v", err)
	}
	if len(papersCross) != 2 {
		t.Errorf("expected 2 papers with cross-list enabled, got %d", len(papersCross))
	}
}

func TestArxivPagination(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		start := r.URL.Query().Get("start")
		var entries []string
		if start == "0" {
			for i := 0; i < arxivPageSize; i++ {
				entries = append(entries, arxivEntry(fmt.Sprintf("2612.%05dv1", i), "cs.AI", fmt.Sprintf("P%d", i), "Abs", "A"))
			}
		} else {
			entries = append(entries, arxivEntry("2612.99999v1", "cs.AI", "Last Paper", "Abs", "A"))
		}
		_, _ = w.Write([]byte(buildArxivFeed(arxivPageSize+1, entries...)))
	}))
	defer server.Close()

	ret := NewArxiv([]string{"cs.AI"}, false, 7,
		WithArxivBaseURL(server.URL),
		WithArxivPageDelay(0),
	)
	papers, err := ret.RetrievePapers(context.Background())
	if err != nil {
		t.Fatalf("pagination failed: %v", err)
	}
	if requests.Load() != 2 {
		t.Errorf("expected 2 paginated requests, got %d", requests.Load())
	}
	if len(papers) != arxivPageSize+1 {
		t.Errorf("expected %d papers, got %d", arxivPageSize+1, len(papers))
	}
}

func TestArxivRetryBehavior(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(buildArxivFeed(1, arxivEntry("2612.00001v1", "cs.AI", "OK", "Abs", "A"))))
	}))
	defer server.Close()

	ret := NewArxiv([]string{"cs.AI"}, false, 7,
		WithArxivBaseURL(server.URL),
		WithArxivBackoff(5*time.Millisecond),
		WithArxivPageDelay(0),
	)
	papers, err := ret.RetrievePapers(context.Background())
	if err != nil {
		t.Fatalf("expected retry success, got %v", err)
	}
	if len(papers) != 1 || attempts.Load() != 2 {
		t.Errorf("len=%d attempts=%d, want 1 and 2", len(papers), attempts.Load())
	}

	// Non-retryable 404
	var notFoundAttempts atomic.Int32
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		notFoundAttempts.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()

	ret404 := NewArxiv([]string{"cs.AI"}, false, 7,
		WithArxivBaseURL(srv404.URL),
		WithArxivBackoff(5*time.Millisecond),
	)
	if _, err := ret404.RetrievePapers(context.Background()); err == nil {
		t.Fatal("expected error on 404")
	}
	if notFoundAttempts.Load() != 1 {
		t.Errorf("expected no retry on 404, got %d attempts", notFoundAttempts.Load())
	}
}
