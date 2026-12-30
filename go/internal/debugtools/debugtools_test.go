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

package debugtools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

func TestCapPapers(t *testing.T) {
	t.Setenv("DEBUG", "true")
	papers := make([]int, 15)
	got := CapPapers(papers)

	if Enabled {
		if len(got) != 10 {
			t.Errorf("debug build: expected 10 papers, got %d", len(got))
		}
	} else {
		if len(got) != 15 {
			t.Errorf("prod build: expected 15 papers, got %d", len(got))
		}
	}
}

func TestDumpEmbeddingInputs(t *testing.T) {
	tmpDir := t.TempDir()
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd failed: %v", err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir failed: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	t.Setenv("DEBUG", "true")
	DumpEmbeddingInputs(
		[]model.Paper{{Abstract: "cand"}},
		[]model.CorpusPaper{{Abstract: "corp"}},
	)

	_, err1 := os.Stat(filepath.Join(tmpDir, "outputs", "embedding_input_s1.json"))
	_, err2 := os.Stat(filepath.Join(tmpDir, "outputs", "embedding_input_s2.json"))

	if Enabled {
		if err1 != nil || err2 != nil {
			t.Errorf("debug build: expected dump files to exist (err1=%v, err2=%v)", err1, err2)
		}
	} else {
		if !os.IsNotExist(err1) || !os.IsNotExist(err2) {
			t.Errorf("prod build: expected no dump files (err1=%v, err2=%v)", err1, err2)
		}
	}
}

func TestSaveEmail(t *testing.T) {
	tmpDir := t.TempDir()
	target := filepath.Join(tmpDir, "nested", "digest.html")
	t.Setenv("SAVE_EMAIL_PATH", target)

	SaveEmail("<h1>Hello</h1>")

	_, err := os.Stat(target)
	if Enabled {
		if err != nil {
			t.Errorf("debug build: expected email file at %s, got err=%v", target, err)
		}
	} else {
		if !os.IsNotExist(err) {
			t.Errorf("prod build: expected no email file, got err=%v", err)
		}
	}
}

func TestSuppressEmail(t *testing.T) {
	t.Setenv("NO_EMAIL", "true")
	got := SuppressEmail()

	if Enabled {
		if !got {
			t.Errorf("debug build: expected SuppressEmail() = true")
		}
	} else {
		if got {
			t.Errorf("prod build: expected SuppressEmail() = false")
		}
	}
}
