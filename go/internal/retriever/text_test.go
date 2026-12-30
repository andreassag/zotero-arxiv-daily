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
	"reflect"
	"testing"
)

func TestCleanText(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", ""},
		{"   hello   world   ", "hello   world"},
		{"line 1\nline 2\n\nline 3\n", "line 1 line 2 line 3"},
		{"\n\n\n", ""},
	}
	for _, tt := range tests {
		if got := CleanText(tt.input); got != tt.expected {
			t.Errorf("CleanText(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseAuthors(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{"", nil},
		{"Smith, J.; Doe, A.", []string{"Smith, J.", "Doe, A."}},
		{"Alice Smith, Bob Jones", []string{"Alice Smith", "Bob Jones"}},
		{"Smith, J., Doe, A.", []string{"Smith, J.", "Doe, A."}},
		{"Single Author", []string{"Single Author"}},
	}
	for _, tt := range tests {
		if got := ParseAuthors(tt.input); !reflect.DeepEqual(got, tt.expected) {
			t.Errorf("ParseAuthors(%q) = %v, want %v", tt.input, got, tt.expected)
		}
	}
}

func TestParseDate(t *testing.T) {
	tests := []struct {
		input    string
		expected string
		ok       bool
	}{
		{"2026-03-02", "2026-03-02", true},
		{"2026-3-2", "2026-03-02", true},
		{"2026-03-2", "2026-03-02", true},
		{"2026-3-02", "2026-03-02", true},
		{"2026-03-02T15:04:05Z", "2026-03-02", true},
		{"invalid", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := ParseDate(tt.input)
		if ok != tt.ok {
			t.Errorf("ParseDate(%q) ok = %v, want %v", tt.input, ok, tt.ok)
			continue
		}
		if ok && got.Format("2006-01-02") != tt.expected {
			t.Errorf("ParseDate(%q) = %s, want %s", tt.input, got.Format("2006-01-02"), tt.expected)
		}
	}
}
