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

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/config"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

// Retriever defines the interface for fetching candidate papers from a preprint server.
type Retriever interface {
	RetrievePapers(ctx context.Context) ([]model.Paper, error)
}

// New constructs a Retriever for the named source ("arxiv", "biorxiv", or "medrxiv").
func New(source string, cfg *config.Config, httpClient *http.Client) (Retriever, error) {
	switch source {
	case "arxiv":
		return NewArxiv(
			cfg.Source.Arxiv.Categories,
			cfg.Source.Arxiv.IncludeCrossList,
			cfg.Executor.LookbackDays,
			WithArxivHTTPClient(httpClient),
		), nil
	case "biorxiv":
		return NewRxiv(
			"biorxiv",
			cfg.Source.Biorxiv.Categories,
			cfg.Executor.LookbackDays,
			WithRxivHTTPClient(httpClient),
		), nil
	case "medrxiv":
		return NewRxiv(
			"medrxiv",
			cfg.Source.Medrxiv.Categories,
			cfg.Executor.LookbackDays,
			WithRxivHTTPClient(httpClient),
		), nil
	default:
		return nil, fmt.Errorf("unsupported retriever source %q", source)
	}
}
