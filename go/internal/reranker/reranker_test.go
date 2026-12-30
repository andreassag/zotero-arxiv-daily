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

package reranker

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/debugtools"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/llm"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

func TestMathHelpers(t *testing.T) {
	v1 := []float64{1.0, 2.0, 3.0}
	v2 := []float64{4.0, 5.0, 6.0}
	if got := dotProduct(v1, v2); got != 32.0 {
		t.Errorf("dotProduct = %f, want 32.0", got)
	}
	if got := dotProduct(nil, v2); got != 0 {
		t.Errorf("dotProduct with nil = %f, want 0", got)
	}

	v := []float64{3.0, 4.0}
	if got := norm(v); got != 5.0 {
		t.Errorf("norm = %f, want 5.0", got)
	}

	normalizeInPlace(v)
	if math.Abs(v[0]-0.6) > 1e-12 || math.Abs(v[1]-0.8) > 1e-12 {
		t.Errorf("normalizeInPlace = %v, want [0.6, 0.8]", v)
	}

	zeroV := []float64{0.0, 0.0}
	normalizeInPlace(zeroV)
	if zeroV[0] != 0 || zeroV[1] != 0 {
		t.Errorf("normalizeInPlace zero vector = %v, want [0, 0]", zeroV)
	}
}

func TestRerankerEmpty(t *testing.T) {
	client := llm.NewClient("fake", "http://fake")
	r := New(client, "test-model", 32)

	papers, err := r.Rerank(context.Background(), nil, []model.CorpusPaper{{Title: "T"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(papers) != 0 {
		t.Errorf("expected 0 papers, got %d", len(papers))
	}

	candidates := []model.Paper{{Title: "C1", Score: 5.0}}
	papers, err = r.Rerank(context.Background(), candidates, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(papers) != 1 || papers[0].Score != 0.0 {
		t.Errorf("expected candidates with score 0.0, got: %+v", papers)
	}
}

type mapEmbedClient struct {
	vectors map[string][]float64
}

func (m *mapEmbedClient) GetEmbeddings(_ context.Context, texts []string, _ string, _ int) ([][]float64, error) {
	out := make([][]float64, len(texts))
	for i, txt := range texts {
		src := m.vectors[txt]
		cp := make([]float64, len(src))
		copy(cp, src)
		out[i] = cp
	}
	return out, nil
}

func TestRerankerMatchesNaivePairwise(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	const (
		numCandidates = 25
		numCorpus     = 40
		dims          = 64
	)

	vecs := make(map[string][]float64, numCandidates+numCorpus)
	makeVec := func() []float64 {
		v := make([]float64, dims)
		for d := range v {
			v[d] = rng.Float64()*2 - 1
		}
		return v
	}

	candidates := make([]model.Paper, numCandidates)
	for i := range candidates {
		abs := fmt.Sprintf("cand-%d", i)
		candidates[i] = model.Paper{Title: abs, Abstract: abs}
		vecs[abs] = makeVec()
	}

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	corpus := make([]model.CorpusPaper, numCorpus)
	for i := range corpus {
		abs := fmt.Sprintf("corp-%d", i)
		corpus[i] = model.CorpusPaper{
			Title:     abs,
			Abstract:  abs,
			AddedDate: now.Add(-time.Duration(i) * 24 * time.Hour),
		}
		vecs[abs] = makeVec()
	}

	ranker := NewWithClient(&mapEmbedClient{vectors: vecs}, "test-model", 7)
	scored, err := ranker.Rerank(context.Background(), candidates, corpus)
	if err != nil {
		t.Fatalf("Rerank failed: %v", err)
	}

	// Compute naive O(N*M*D) pairwise reference.
	weights := make([]float64, numCorpus)
	var sumW float64
	for i := range corpus {
		weights[i] = 1.0 / (1.0 + math.Log10(float64(i+1)))
		sumW += weights[i]
	}
	for i := range weights {
		weights[i] /= sumW
	}

	normVec := func(src []float64) []float64 {
		cp := make([]float64, len(src))
		copy(cp, src)
		normalizeInPlace(cp)
		return cp
	}

	expected := make(map[string]float64, numCandidates)
	for _, c := range candidates {
		cVec := normVec(vecs[c.Abstract])
		var total float64
		for k, z := range corpus {
			zVec := normVec(vecs[z.Abstract])
			total += dotProduct(cVec, zVec) * weights[k]
		}
		expected[c.Title] = total * 10.0
	}

	for _, p := range scored {
		diff := math.Abs(p.Score - expected[p.Title])
		if diff > 1e-12 {
			t.Errorf("paper %s score mismatch: centroid=%.15f naive=%.15f diff=%.3e", p.Title, p.Score, expected[p.Title], diff)
		}
	}
}

func TestRerankerScoringAndDebugData(t *testing.T) {
	tmpDir := t.TempDir()
	origWd, _ := os.Getwd()
	_ = os.Chdir(tmpDir)
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	t.Setenv("DEBUG", "true")

	vecs := map[string][]float64{
		"Match text":    {1.0, 0.0},
		"Orthogonal":    {0.0, 1.0},
		"Corpus anchor": {1.0, 0.0},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		type embData struct {
			Object    string    `json:"object"`
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		}
		resp := struct {
			Object string    `json:"object"`
			Data   []embData `json:"data"`
		}{Object: "list"}
		for i, text := range req.Input {
			resp.Data = append(resp.Data, embData{
				Object:    "embedding",
				Index:     i,
				Embedding: vecs[text],
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	llmClient := llm.NewClient("fake", server.URL)
	ranker := New(llmClient, "test-model", 2)

	candidates := []model.Paper{
		{Title: "Orthogonal Paper", Abstract: "Orthogonal"},
		{Title: "Matching Paper", Abstract: "Match text"},
	}
	corpus := []model.CorpusPaper{
		{Title: "Corpus Paper", Abstract: "Corpus anchor", AddedDate: time.Now()},
	}

	scored, err := ranker.Rerank(context.Background(), candidates, corpus)
	if err != nil {
		t.Fatalf("Rerank failed: %v", err)
	}
	if len(scored) != 2 || scored[0].Title != "Matching Paper" {
		t.Fatalf("expected Matching Paper ranked first, got %+v", scored)
	}
	if scored[0].Score <= scored[1].Score {
		t.Errorf("expected scored[0] (%f) > scored[1] (%f)", scored[0].Score, scored[1].Score)
	}

	_, err1 := os.Stat(filepath.Join(tmpDir, "outputs", "embedding_input_s1.json"))
	_, err2 := os.Stat(filepath.Join(tmpDir, "outputs", "embedding_input_s2.json"))
	if debugtools.Enabled {
		if err1 != nil || err2 != nil {
			t.Errorf("debug build: expected dump files to exist (err1=%v, err2=%v)", err1, err2)
		}
	} else {
		if !os.IsNotExist(err1) || !os.IsNotExist(err2) {
			t.Errorf("prod build: expected no dump files (err1=%v, err2=%v)", err1, err2)
		}
	}
}
