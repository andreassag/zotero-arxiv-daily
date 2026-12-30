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
	"strings"
	"time"
)

const maxResponseBytes = 10 << 20 // 10 MB limit for HTTP responses

// CleanText normalizes whitespace and removes line breaks from paper titles or abstracts.
func CleanText(text string) string {
	lines := strings.Split(text, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		if s := strings.TrimSpace(line); s != "" {
			cleaned = append(cleaned, s)
		}
	}
	return strings.Join(cleaned, " ")
}

// ParseAuthors splits author strings formatted with semicolons or commas.
func ParseAuthors(creator string) []string {
	creator = strings.TrimSpace(creator)
	if creator == "" {
		return nil
	}
	if strings.Contains(creator, ";") {
		parts := strings.Split(creator, ";")
		authors := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				authors = append(authors, s)
			}
		}
		return authors
	}
	parts := strings.Split(creator, ",")
	var authors []string
	for i := 0; i < len(parts); i++ {
		p := strings.TrimSpace(parts[i])
		if p == "" {
			continue
		}
		if i+1 < len(parts) {
			next := strings.TrimSpace(parts[i+1])
			if !strings.Contains(next, " ") || len(next) <= 3 || strings.HasSuffix(next, ".") {
				authors = append(authors, p+", "+next)
				i++
				continue
			}
		}
		authors = append(authors, p)
	}
	return authors
}

// ParseDate parses date strings in standard and unpadded ISO-like formats into UTC midnight.
func ParseDate(d string) (time.Time, bool) {
	d = strings.TrimSpace(d)
	if d == "" {
		return time.Time{}, false
	}
	layouts := []string{
		"2006-01-02",
		"2006-1-2",
		"2006-01-2",
		"2006-1-02",
		time.RFC3339,
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, d); err == nil {
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true
		}
	}
	return time.Time{}, false
}
