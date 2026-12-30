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

package email

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

func BenchmarkRenderAndEncodeEmail_100Papers(b *testing.B) {
	abstract := strings.Repeat("We engineered a *Saccharomyces cerevisiae* strain using **CRISPR-Cas9** and measured expression profiles across biological replicates (`p < 0.01`). ", 8)
	tldr := "This paper introduces a scalable *in vivo* method for multiplexed editing with high specificity and low off-target activity."

	papers := make([]model.Paper, 100)
	for i := range papers {
		papers[i] = model.Paper{
			Source:       "biorxiv",
			Title:        fmt.Sprintf("Multiplexed genome engineering in *E. coli* (Study %d)", i),
			Authors:      []string{"Alice Smith", "Bob Jones", "Carol Lee", "David Kim", "Eve Brown", "Frank Wu"},
			Affiliations: []string{"Stanford University", "MIT", "ETH Zurich"},
			Abstract:     abstract,
			TLDR:         tldr,
			Score:        7.4,
			URL:          fmt.Sprintf("https://www.biorxiv.org/content/10.1101/2026.12.25.%06dv1", i),
			PDFURL:       fmt.Sprintf("https://www.biorxiv.org/content/10.1101/2026.12.25.%06dv1.full.pdf", i),
		}
	}

	start := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	subject := fmt.Sprintf("Weekly Research Digest (%s)", formatSubjectDateRange(start, end))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		htmlBody := RenderEmail(papers, start, end)
		if _, err := buildMIMEMessage("digest@example.com", "you@example.com", subject, htmlBody); err != nil {
			b.Fatalf("buildMIMEMessage failed: %v", err)
		}
	}
}
