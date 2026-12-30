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

//go:build bench

package config

import (
	"os"
	"strings"
	"time"
)

const (
	// LLMMaxTokens is the default max completion token budget for TL;DR generation.
	LLMMaxTokens = 65536
	// EmbeddingBatchSize is the batch size used when streaming embeddings.
	EmbeddingBatchSize = 32
)

func mockBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("BENCH_MOCK_BASE_URL")), "/")
}

// GeminiBaseURL routes OpenAI-compatible Gemini calls to the local benchmark mock server.
func GeminiBaseURL() string {
	return mockBaseURL() + "/openai/"
}

// ZoteroBaseURL routes Zotero API calls to the local benchmark mock server.
func ZoteroBaseURL() string {
	return mockBaseURL() + "/zotero"
}

// ArxivAPIBaseURL routes arXiv Export API calls to the local benchmark mock server.
func ArxivAPIBaseURL() string {
	return mockBaseURL() + "/arxiv"
}

// ArxivHTMLBaseURL routes arXiv HTML affiliation calls to the local benchmark mock server.
func ArxivHTMLBaseURL() string {
	return mockBaseURL() + "/arxiv-html"
}

// BiorxivAPIBaseURL routes bioRxiv/medRxiv details calls to the local benchmark mock server.
func BiorxivAPIBaseURL() string {
	return mockBaseURL() + "/rxiv"
}

// BiorxivRSSBaseURL routes bioRxiv RSS fallback calls to the local benchmark mock server.
func BiorxivRSSBaseURL() string {
	return mockBaseURL() + "/biorxiv-rss"
}

// MedrxivRSSBaseURL routes medRxiv RSS fallback calls to the local benchmark mock server.
func MedrxivRSSBaseURL() string {
	return mockBaseURL() + "/medrxiv-rss"
}

// RxivContentBaseURL routes bioRxiv/medRxiv web page lookups to the local benchmark mock server.
func RxivContentBaseURL(server string) string {
	return mockBaseURL() + "/content/" + server
}

// OpenAlexWorksURL routes OpenAlex lookups to the local benchmark mock server.
func OpenAlexWorksURL() string {
	return mockBaseURL() + "/openalex"
}

// ArxivPageDelay disables pagination sleep during synthetic benchmarking.
func ArxivPageDelay() time.Duration {
	return 0
}
