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
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

type syntheticEmbedClient struct {
	dims int
	pool [][]float64
}

func newSyntheticEmbedClient(dims, poolSize int) *syntheticEmbedClient {
	pool := make([][]float64, poolSize)
	for p := range pool {
		v := make([]float64, dims)
		for d := range v {
			v[d] = math.Sin(float64(p*31+d) * 0.01)
		}
		pool[p] = v
	}
	return &syntheticEmbedClient{dims: dims, pool: pool}
}

func (s *syntheticEmbedClient) GetEmbeddings(_ context.Context, texts []string, _ string, _ int) ([][]float64, error) {
	out := make([][]float64, len(texts))
	for i := range texts {
		// Copy to mimic freshly decoded JSON slices that normalizeInPlace mutates.
		src := s.pool[i%len(s.pool)]
		cp := make([]float64, s.dims)
		copy(cp, src)
		out[i] = cp
	}
	return out, nil
}

func runRerankBenchmark(b *testing.B, corpusCount, candidateCount, dims int) {
	b.Helper()
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)

	corpus := make([]model.CorpusPaper, corpusCount)
	for i := range corpus {
		corpus[i] = model.CorpusPaper{
			Title:     fmt.Sprintf("Corpus Paper %d", i),
			Abstract:  fmt.Sprintf("Synthetic abstract %d for benchmark corpus evaluation.", i),
			AddedDate: now.Add(-time.Duration(i) * 24 * time.Hour),
		}
	}

	candidates := make([]model.Paper, candidateCount)
	for i := range candidates {
		candidates[i] = model.Paper{
			Source:   "biorxiv",
			Title:    fmt.Sprintf("Candidate Paper %d", i),
			Abstract: fmt.Sprintf("Synthetic candidate abstract %d for weekly preprint ranking.", i),
		}
	}

	ranker := NewWithClient(newSyntheticEmbedClient(dims, 32), "gemini-embedding-2", 32)
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ranker.Rerank(ctx, candidates, corpus); err != nil {
			b.Fatalf("Rerank failed: %v", err)
		}
	}
}

func BenchmarkRerank_TypicalWeekly_300x500_3072d(b *testing.B) {
	runRerankBenchmark(b, 300, 500, 3072)
}

func BenchmarkRerank_StressWeekly_1500x2500_3072d(b *testing.B) {
	runRerankBenchmark(b, 1500, 2500, 3072)
}
