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

//go:build !debug

package debugtools

import "github.com/exTerEX/zotero-arxiv-daily/go/internal/model"

// Enabled reports whether debug/dry-run helpers were compiled into the binary.
const Enabled = false

// CapPapers is a no-op in production builds.
func CapPapers[T any](papers []T) []T { return papers }

// DumpEmbeddingInputs is a no-op in production builds.
func DumpEmbeddingInputs(_ []model.Paper, _ []model.CorpusPaper) {}

// SaveEmail is a no-op in production builds.
func SaveEmail(_ string) {}

// SuppressEmail always returns false in production builds.
func SuppressEmail() bool { return false }
