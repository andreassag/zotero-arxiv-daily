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

//go:build debug

package debugtools

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

// Enabled reports whether debug/dry-run helpers were compiled into the binary.
const Enabled = true

const maxDebugPapers = 10

func isDebugFlag() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DEBUG"))) {
	case "true", "1", "yes":
		return true
	default:
		return false
	}
}

// CapPapers truncates retrieved paper slices to 10 entries when DEBUG is enabled.
func CapPapers[T any](papers []T) []T {
	if isDebugFlag() && len(papers) > maxDebugPapers {
		return papers[:maxDebugPapers]
	}
	return papers
}

// DumpEmbeddingInputs writes candidate and corpus abstracts to outputs/ when DEBUG is enabled.
func DumpEmbeddingInputs(candidates []model.Paper, corpus []model.CorpusPaper) {
	if !isDebugFlag() {
		return
	}
	if err := os.MkdirAll("outputs", 0750); err != nil {
		slog.Warn("Failed to create outputs directory for debug data", "error", err)
		return
	}

	s1 := make([]string, 0, len(candidates))
	for _, c := range candidates {
		s1 = append(s1, c.Abstract)
	}
	if data, err := json.MarshalIndent(s1, "", "  "); err == nil {
		if err := os.WriteFile("outputs/embedding_input_s1.json", data, 0600); err == nil {
			slog.Debug("Saved candidate abstracts to outputs/embedding_input_s1.json")
		}
	}

	s2 := make([]string, 0, len(corpus))
	for _, c := range corpus {
		s2 = append(s2, c.Abstract)
	}
	if data, err := json.MarshalIndent(s2, "", "  "); err == nil {
		if err := os.WriteFile("outputs/embedding_input_s2.json", data, 0600); err == nil {
			slog.Debug("Saved corpus abstracts to outputs/embedding_input_s2.json")
		}
	}
}

// SaveEmail writes the rendered HTML email digest to SAVE_EMAIL_PATH when set.
func SaveEmail(htmlContent string) {
	rawPath := strings.TrimSpace(os.Getenv("SAVE_EMAIL_PATH"))
	if rawPath == "" {
		return
	}
	savePath := filepath.Clean(rawPath)
	if dir := filepath.Dir(savePath); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0750); err != nil {
			slog.Error("Failed to create directory for saved email", "dir", dir, "error", err)
			return
		}
	}
	if err := os.WriteFile(savePath, []byte(htmlContent), 0600); err != nil {
		slog.Error("Failed to save email output to file", "path", savePath, "error", err)
		return
	}
	slog.Info("Saved email content to local file", "path", savePath)
}

// SuppressEmail returns true when NO_EMAIL evaluates to true.
func SuppressEmail() bool {
	val, exists := os.LookupEnv("NO_EMAIL")
	if !exists {
		return false
	}
	b, err := strconv.ParseBool(strings.TrimSpace(val))
	if err != nil {
		return false
	}
	return b
}
