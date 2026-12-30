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
	"testing"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

func TestFilterCorpus(t *testing.T) {
	inc, err := compileGlobs([]string{"2026/**", "reading/*"})
	if err != nil {
		t.Fatalf("compile include globs: %v", err)
	}
	ign, err := compileGlobs([]string{"**/archive"})
	if err != nil {
		t.Fatalf("compile ignore globs: %v", err)
	}

	exec := &Executor{
		includeRegs: inc,
		ignoreRegs:  ign,
	}

	input := []model.CorpusPaper{
		{Title: "Match 2026", Paths: []string{"2026/genomics/crispr"}},
		{Title: "Match reading", Paths: []string{"reading/ml"}},
		{Title: "Ignored archive", Paths: []string{"2026/archive"}},
		{Title: "Unmatched", Paths: []string{"2024/old"}},
	}

	got := exec.filterCorpus(input)
	if len(got) != 2 {
		t.Fatalf("expected 2 filtered papers, got %d: %+v", len(got), got)
	}
	if got[0].Title != "Match 2026" || got[1].Title != "Match reading" {
		t.Errorf("unexpected filtered papers: %+v", got)
	}
}
