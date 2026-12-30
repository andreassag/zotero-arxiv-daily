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
	"sort"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/debugtools"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/llm"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

// EmbeddingClient abstracts batch embedding retrieval for testing and benchmarking.
type EmbeddingClient interface {
	GetEmbeddings(ctx context.Context, texts []string, model string, batchSize int) ([][]float64, error)
}

// Reranker ranks candidate papers against a Zotero corpus using a streaming weighted centroid.
type Reranker struct {
	embedClient EmbeddingClient
	modelName   string
	batchSize   int
}

// New creates a Reranker backed by the given LLM client.
func New(llmClient *llm.Client, modelName string, batchSize int) *Reranker {
	return NewWithClient(llmClient, modelName, batchSize)
}

// NewWithClient creates a Reranker backed by any EmbeddingClient implementation.
func NewWithClient(embedClient EmbeddingClient, modelName string, batchSize int) *Reranker {
	return &Reranker{
		embedClient: embedClient,
		modelName:   modelName,
		batchSize:   batchSize,
	}
}

// Rerank scores and sorts candidates by recency-weighted cosine similarity against the corpus.
//
// Because dot products are linear, the weighted sum over all normalized corpus vectors equals
// the dot product against a single weighted centroid vector:
//
//	sum_k w_k (c_j · z_k) = c_j · (sum_k w_k z_k)
//
// Streaming batches reduces memory from O((N+M)·D) to O(batchSize·D) and compute from O(N·M·D)
// to O((N+M)·D) with mathematically identical results.
func (r *Reranker) Rerank(ctx context.Context, candidates []model.Paper, corpus []model.CorpusPaper) ([]model.Paper, error) {
	if len(candidates) == 0 || len(corpus) == 0 {
		scored := make([]model.Paper, len(candidates))
		copy(scored, candidates)
		for i := range scored {
			scored[i].Score = 0.0
		}
		return scored, nil
	}

	// 1. Sort corpus newest-first and compute normalized logarithmic recency weights.
	sortedCorpus := make([]model.CorpusPaper, len(corpus))
	copy(sortedCorpus, corpus)
	sort.Slice(sortedCorpus, func(i, j int) bool {
		return sortedCorpus[i].AddedDate.After(sortedCorpus[j].AddedDate)
	})

	weights := make([]float64, len(sortedCorpus))
	var weightSum float64
	for i := range sortedCorpus {
		w := 1.0 / (1.0 + math.Log10(float64(i+1)))
		weights[i] = w
		weightSum += w
	}
	for i := range weights {
		weights[i] /= weightSum
	}

	// 2. Optional debug dump (compiled out in production builds).
	debugtools.DumpEmbeddingInputs(candidates, sortedCorpus)

	batchSize := r.batchSize
	if batchSize <= 0 {
		batchSize = 32
	}

	// 3. Stream corpus embeddings into the weighted centroid.
	var centroid []float64
	batchTexts := make([]string, 0, batchSize)

	for start := 0; start < len(sortedCorpus); start += batchSize {
		end := start + batchSize
		if end > len(sortedCorpus) {
			end = len(sortedCorpus)
		}
		batchTexts = batchTexts[:0]
		for i := start; i < end; i++ {
			batchTexts = append(batchTexts, sortedCorpus[i].Abstract)
		}

		embeds, err := r.embedClient.GetEmbeddings(ctx, batchTexts, r.modelName, len(batchTexts))
		if err != nil {
			return nil, fmt.Errorf("failed to fetch corpus embeddings: %w", err)
		}
		if len(embeds) < len(batchTexts) {
			return nil, fmt.Errorf("embedding service returned %d embeddings, expected %d", len(embeds), len(batchTexts))
		}

		for i, vec := range embeds[:len(batchTexts)] {
			if len(vec) == 0 {
				continue
			}
			if centroid == nil {
				centroid = make([]float64, len(vec))
			} else if len(vec) != len(centroid) {
				return nil, fmt.Errorf("mismatched embedding dimension: got %d, expected %d", len(vec), len(centroid))
			}
			normalizeInPlace(vec)
			w := weights[start+i]
			for d := range centroid {
				centroid[d] += vec[d] * w
			}
		}
	}

	// 4. Stream candidate embeddings and score against the centroid.
	scoredCandidates := make([]model.Paper, len(candidates))
	copy(scoredCandidates, candidates)

	if len(centroid) > 0 {
		for start := 0; start < len(scoredCandidates); start += batchSize {
			end := start + batchSize
			if end > len(scoredCandidates) {
				end = len(scoredCandidates)
			}
			batchTexts = batchTexts[:0]
			for i := start; i < end; i++ {
				batchTexts = append(batchTexts, scoredCandidates[i].Abstract)
			}

			embeds, err := r.embedClient.GetEmbeddings(ctx, batchTexts, r.modelName, len(batchTexts))
			if err != nil {
				return nil, fmt.Errorf("failed to fetch candidate embeddings: %w", err)
			}
			if len(embeds) < len(batchTexts) {
				return nil, fmt.Errorf("embedding service returned %d embeddings, expected %d", len(embeds), len(batchTexts))
			}

			for i, vec := range embeds[:len(batchTexts)] {
				normalizeInPlace(vec)
				scoredCandidates[start+i].Score = dotProduct(vec, centroid) * 10.0
			}
		}
	}

	// 5. Sort by score descending.
	sort.Slice(scoredCandidates, func(i, j int) bool {
		return scoredCandidates[i].Score > scoredCandidates[j].Score
	})

	return scoredCandidates, nil
}

func dotProduct(v1, v2 []float64) float64 {
	if len(v1) != len(v2) || len(v1) == 0 {
		return 0
	}
	var sum float64
	for i := range v1 {
		sum += v1[i] * v2[i]
	}
	return sum
}

func norm(v []float64) float64 {
	var sum float64
	for _, val := range v {
		sum += val * val
	}
	return math.Sqrt(sum)
}

func normalizeInPlace(v []float64) {
	n := norm(v)
	if n == 0 {
		return
	}
	inv := 1.0 / n
	for i := range v {
		v[i] *= inv
	}
}
