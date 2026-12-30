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

package config

import (
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/debugtools"
)

func setMinimalValidEnv(t *testing.T) {
	t.Helper()
	// Clear relevant env vars for isolation.
	for _, k := range []string{
		"ZOTERO_ID", "ZOTERO_KEY", "ZOTERO_INCLUDE_PATH", "ZOTERO_IGNORE_PATH",
		"SOURCES", "LOOKBACK_DAYS", "ARXIV_CATEGORIES", "ARXIV_INCLUDE_CROSS_LIST",
		"BIORXIV_CATEGORIES", "MEDRXIV_CATEGORIES",
		"SMTP_SERVER", "SMTP_PORT", "SMTP_USERNAME", "SMTP_PASSWORD", "SMTP_SENDER", "SMTP_RECEIVER",
		"LLM_API_KEY", "LLM_MODEL", "LLM_LANGUAGE", "LLM_RPM", "LLM_TPM", "LLM_RPD",
		"EMBEDDING_API_KEY", "EMBEDDING_MODEL", "EMBEDDING_RPM", "EMBEDDING_TPM", "EMBEDDING_RPD",
		"MAX_PAPER_NUM", "SEND_EMPTY", "PORT", "LOG_LEVEL", "RUN_TIMEOUT", "NO_EMAIL",
	} {
		orig, existed := os.LookupEnv(k)
		_ = os.Unsetenv(k)
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(k, orig)
			} else {
				_ = os.Unsetenv(k)
			}
		})
	}
	t.Setenv("ZOTERO_ID", "12345")
	t.Setenv("ZOTERO_KEY", "zot-key")
	t.Setenv("LLM_API_KEY", "llm-key")
	t.Setenv("SMTP_SERVER", "smtp.example.com")
	t.Setenv("SMTP_SENDER", "digest@example.com")
	t.Setenv("SMTP_RECEIVER", "you@example.com")
}

func TestLoadFromEnvDefaults(t *testing.T) {
	setMinimalValidEnv(t)

	t.Setenv("SMTP_PASSWORD", "test-pass")
	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.Executor.LookbackDays != 7 {
		t.Errorf("LookbackDays = %d, want 7", cfg.Executor.LookbackDays)
	}
	if !reflect.DeepEqual(cfg.Executor.Sources, []string{"biorxiv"}) {
		t.Errorf("Sources = %v, want [biorxiv]", cfg.Executor.Sources)
	}
	if len(cfg.Source.Biorxiv.Categories) != 6 {
		t.Errorf("expected 6 default biorxiv categories, got %v", cfg.Source.Biorxiv.Categories)
	}
	if cfg.Email.SMTPPort != 587 {
		t.Errorf("SMTPPort = %d, want 587", cfg.Email.SMTPPort)
	}
	if cfg.Email.SMTPUser != "digest@example.com" {
		t.Errorf("SMTPUser fallback = %q, want digest@example.com", cfg.Email.SMTPUser)
	}
	if cfg.Reranker.APIKey != "llm-key" {
		t.Errorf("Reranker.APIKey fallback = %q, want llm-key", cfg.Reranker.APIKey)
	}
	if cfg.LLM.Model != "gemini-3.8-flash" {
		t.Errorf("LLM.Model = %q, want gemini-3.8-flash", cfg.LLM.Model)
	}
	if cfg.Reranker.Model != "gemini-embedding-2" {
		t.Errorf("Reranker.Model = %q, want gemini-embedding-2", cfg.Reranker.Model)
	}
	if cfg.LLM.MaxTokens != 65536 {
		t.Errorf("LLM.MaxTokens = %d, want 65536", cfg.LLM.MaxTokens)
	}
	if cfg.Reranker.BatchSize != 32 {
		t.Errorf("Reranker.BatchSize = %d, want 32", cfg.Reranker.BatchSize)
	}
	if cfg.LLM.RateLimit.RPM != 5 || cfg.LLM.RateLimit.TPM != 250000 || cfg.LLM.RateLimit.RPD != 20 {
		t.Errorf("unexpected LLM rate limits: %+v", cfg.LLM.RateLimit)
	}
	if cfg.Reranker.RateLimit.RPM != 100 || cfg.Reranker.RateLimit.TPM != 30000 || cfg.Reranker.RateLimit.RPD != 1000 {
		t.Errorf("unexpected Reranker rate limits: %+v", cfg.Reranker.RateLimit)
	}
	if cfg.Executor.MaxPaperNum != 100 {
		t.Errorf("MaxPaperNum = %d, want 100", cfg.Executor.MaxPaperNum)
	}
	if cfg.Runtime.Port != 8080 {
		t.Errorf("Port = %d, want 8080", cfg.Runtime.Port)
	}
	if cfg.Runtime.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want info", cfg.Runtime.LogLevel)
	}
	if cfg.Runtime.RunTimeout != 55*time.Minute {
		t.Errorf("RunTimeout = %v, want 55m", cfg.Runtime.RunTimeout)
	}
}

func TestLoadFromEnvOverrides(t *testing.T) {
	setMinimalValidEnv(t)
	t.Setenv("SOURCES", " arXiv , BioRxiv, medrxiv ")
	t.Setenv("ARXIV_CATEGORIES", "cs.AI, cs.LG")
	t.Setenv("ARXIV_INCLUDE_CROSS_LIST", "true")
	t.Setenv("BIORXIV_CATEGORIES", "genomics, bioinformatics")
	t.Setenv("MEDRXIV_CATEGORIES", "neurology")
	t.Setenv("ZOTERO_INCLUDE_PATH", "2026/**, ml/*")
	t.Setenv("ZOTERO_IGNORE_PATH", "archive/**")
	t.Setenv("LOOKBACK_DAYS", "14")
	t.Setenv("SMTP_PORT", "465")
	t.Setenv("SMTP_USERNAME", "smtp-user")
	t.Setenv("SMTP_PASSWORD", "smtp-pass")
	t.Setenv("EMBEDDING_API_KEY", "emb-key")
	t.Setenv("LLM_RPM", "0")
	t.Setenv("EMBEDDING_RPD", "0")
	t.Setenv("SEND_EMPTY", "true")
	t.Setenv("MAX_PAPER_NUM", "50")
	t.Setenv("PORT", "9090")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("RUN_TIMEOUT", "40m")

	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !reflect.DeepEqual(cfg.Executor.Sources, []string{"arxiv", "biorxiv", "medrxiv"}) {
		t.Errorf("Sources = %v", cfg.Executor.Sources)
	}
	if !reflect.DeepEqual(cfg.Source.Arxiv.Categories, []string{"cs.AI", "cs.LG"}) || !cfg.Source.Arxiv.IncludeCrossList {
		t.Errorf("unexpected arxiv config: %+v", cfg.Source.Arxiv)
	}
	if !reflect.DeepEqual(cfg.Source.Biorxiv.Categories, []string{"genomics", "bioinformatics"}) {
		t.Errorf("unexpected biorxiv config: %+v", cfg.Source.Biorxiv)
	}
	if !reflect.DeepEqual(cfg.Source.Medrxiv.Categories, []string{"neurology"}) {
		t.Errorf("unexpected medrxiv config: %+v", cfg.Source.Medrxiv)
	}
	if !reflect.DeepEqual(cfg.Zotero.IncludePath, []string{"2026/**", "ml/*"}) {
		t.Errorf("unexpected include paths: %v", cfg.Zotero.IncludePath)
	}
	if !reflect.DeepEqual(cfg.Zotero.IgnorePath, []string{"archive/**"}) {
		t.Errorf("unexpected ignore paths: %v", cfg.Zotero.IgnorePath)
	}
	if cfg.Executor.LookbackDays != 14 {
		t.Errorf("LookbackDays = %d, want 14", cfg.Executor.LookbackDays)
	}
	if cfg.Email.SMTPPort != 465 || cfg.Email.SMTPUser != "smtp-user" || cfg.Email.SenderPassword != "smtp-pass" {
		t.Errorf("unexpected email config: %+v", cfg.Email)
	}
	if cfg.Reranker.APIKey != "emb-key" {
		t.Errorf("Reranker.APIKey = %q, want emb-key", cfg.Reranker.APIKey)
	}
	// Explicit "0" disables rate limit while unset keeps default.
	if cfg.LLM.RateLimit.RPM != 0 || cfg.LLM.RateLimit.TPM != 250000 {
		t.Errorf("unexpected LLM rate limits: %+v", cfg.LLM.RateLimit)
	}
	if cfg.Reranker.RateLimit.RPD != 0 || cfg.Reranker.RateLimit.RPM != 100 {
		t.Errorf("unexpected Reranker rate limits: %+v", cfg.Reranker.RateLimit)
	}
	if !cfg.Executor.SendEmpty || cfg.Executor.MaxPaperNum != 50 {
		t.Errorf("unexpected executor config: %+v", cfg.Executor)
	}
	if cfg.Runtime.Port != 9090 || cfg.Runtime.LogLevel != slog.LevelDebug || cfg.Runtime.RunTimeout != 40*time.Minute {
		t.Errorf("unexpected runtime config: %+v", cfg.Runtime)
	}
}

func TestLoadFromEnvValidation(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"missing ZOTERO_ID", map[string]string{"ZOTERO_ID": ""}, "ZOTERO_ID"},
		{"missing ZOTERO_KEY", map[string]string{"ZOTERO_KEY": ""}, "ZOTERO_KEY"},
		{"missing LLM_API_KEY", map[string]string{"LLM_API_KEY": ""}, "LLM_API_KEY"},
		{"invalid SMTP_PORT", map[string]string{"SMTP_PORT": "99999"}, "SMTP_PORT"},
		{"non-numeric PORT", map[string]string{"PORT": "abc"}, "PORT"},
		{"invalid LOOKBACK_DAYS", map[string]string{"LOOKBACK_DAYS": "0"}, "LOOKBACK_DAYS"},
		{"invalid bool", map[string]string{"SEND_EMPTY": "maybe"}, "SEND_EMPTY"},
		{"invalid duration", map[string]string{"RUN_TIMEOUT": "forever"}, "RUN_TIMEOUT"},
		{"invalid LOG_LEVEL", map[string]string{"LOG_LEVEL": "verbose"}, "LOG_LEVEL"},
		{"unknown source", map[string]string{"SOURCES": "chemrxiv"}, "unsupported source"},
		{"arxiv missing categories", map[string]string{"SOURCES": "arxiv"}, "ARXIV_CATEGORIES"},
		{"medrxiv missing categories", map[string]string{"SOURCES": "medrxiv"}, "MEDRXIV_CATEGORIES"},
		{"biorxiv empty categories", map[string]string{"SOURCES": "biorxiv", "BIORXIV_CATEGORIES": ""}, "BIORXIV_CATEGORIES"},
		{"negative rate limit", map[string]string{"LLM_RPM": "-1"}, "LLM_RPM"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setMinimalValidEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := LoadFromEnv()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestLoadFromEnvUnauthSMTPSkipsUserFallback(t *testing.T) {
	setMinimalValidEnv(t)
	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Email.SMTPUser != "" {
		t.Errorf("expected empty SMTPUser when SMTP_PASSWORD is unset, got %q", cfg.Email.SMTPUser)
	}
}

func TestLoadFromEnvSuppressEmail(t *testing.T) {
	setMinimalValidEnv(t)
	t.Setenv("SMTP_SERVER", "")
	t.Setenv("SMTP_SENDER", "")
	t.Setenv("SMTP_RECEIVER", "")
	t.Setenv("NO_EMAIL", "true")

	_, err := LoadFromEnv()
	if debugtools.Enabled {
		if err != nil {
			t.Errorf("debug build with NO_EMAIL=true should skip SMTP validation, got: %v", err)
		}
	} else {
		if err == nil || !strings.Contains(err.Error(), "SMTP_SERVER") {
			t.Errorf("prod build should still require SMTP_SERVER, got: %v", err)
		}
	}
}
