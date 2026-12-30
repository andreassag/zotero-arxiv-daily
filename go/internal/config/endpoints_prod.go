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

//go:build !bench

package config

import "time"

const (
	// LLMMaxTokens is the default max completion token budget for TL;DR generation.
	LLMMaxTokens = 65536
	// EmbeddingBatchSize is the batch size used when streaming embeddings.
	EmbeddingBatchSize = 32
)

// GeminiBaseURL returns the embedded OpenAI-compatible Gemini endpoint URL.
func GeminiBaseURL() string {
	return "https://generativelanguage.googleapis.com/v1beta/openai/"
}

// ZoteroBaseURL returns the embedded Zotero Web API base URL.
func ZoteroBaseURL() string {
	return "https://api.zotero.org"
}

// ArxivAPIBaseURL returns the embedded arXiv Export API query URL.
func ArxivAPIBaseURL() string {
	return "https://export.arxiv.org/api/query"
}

// ArxivHTMLBaseURL returns the embedded arXiv HTML paper base URL.
func ArxivHTMLBaseURL() string {
	return "https://arxiv.org/html"
}

// BiorxivAPIBaseURL returns the embedded bioRxiv/medRxiv details API base URL.
func BiorxivAPIBaseURL() string {
	return "https://api.biorxiv.org/details"
}

// BiorxivRSSBaseURL returns the embedded bioRxiv RSS fallback URL.
func BiorxivRSSBaseURL() string {
	return "https://connect.biorxiv.org/biorxiv_xml.php"
}

// MedrxivRSSBaseURL returns the embedded medRxiv RSS fallback URL.
func MedrxivRSSBaseURL() string {
	return "https://connect.medrxiv.org/medrxiv_xml.php"
}

// RxivContentBaseURL returns the content page base URL for bioRxiv or medRxiv.
func RxivContentBaseURL(server string) string {
	return "https://www." + server + ".org/content"
}

// OpenAlexWorksURL returns the embedded OpenAlex works lookup URL.
func OpenAlexWorksURL() string {
	return "https://api.openalex.org/works"
}

// ArxivPageDelay returns the etiquette delay between paginated arXiv API requests.
func ArxivPageDelay() time.Duration {
	return 3 * time.Second
}
