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
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/debugtools"
)

var defaultBiorxivCategories = []string{
	"bioengineering",
	"bioinformatics",
	"genomics",
	"microbiology",
	"molecular biology",
	"synthetic biology",
}

// ZoteroConfig configures Zotero Web API access and collection filtering.
type ZoteroConfig struct {
	UserID      string
	APIKey      string
	IncludePath []string
	IgnorePath  []string
}

// ArxivConfig configures arXiv retrieval.
type ArxivConfig struct {
	Categories       []string
	IncludeCrossList bool
}

// RxivCategoryConfig configures bioRxiv or medRxiv category filters.
type RxivCategoryConfig struct {
	Categories []string
}

// SourceConfig configures all supported preprint sources.
type SourceConfig struct {
	Arxiv   ArxivConfig
	Biorxiv RxivCategoryConfig
	Medrxiv RxivCategoryConfig
}

// EmailConfig configures SMTP delivery.
type EmailConfig struct {
	Sender         string
	Receiver       string
	SMTPServer     string
	SMTPPort       int
	SMTPUser       string
	SenderPassword string
}

// RateLimitConfig configures sliding-window API rate limits (0 disables a limit).
type RateLimitConfig struct {
	RPM int
	TPM int
	RPD int
}

// LLMConfig configures TL;DR and fallback affiliation LLM calls.
type LLMConfig struct {
	APIKey    string
	Model     string
	Language  string
	MaxTokens int
	RateLimit RateLimitConfig
}

// RerankerConfig configures embedding-based similarity scoring.
type RerankerConfig struct {
	APIKey    string
	Model     string
	BatchSize int
	RateLimit RateLimitConfig
}

// ExecutorConfig configures workflow execution behavior.
type ExecutorConfig struct {
	SendEmpty    bool
	MaxPaperNum  int
	LookbackDays int
	Sources      []string
}

// RuntimeConfig configures the HTTP container server and logging.
type RuntimeConfig struct {
	Port       int
	LogLevel   slog.Level
	RunTimeout time.Duration
}

// Config aggregates all application configuration loaded from environment variables.
type Config struct {
	Zotero   ZoteroConfig
	Source   SourceConfig
	Email    EmailConfig
	LLM      LLMConfig
	Reranker RerankerConfig
	Executor ExecutorConfig
	Runtime  RuntimeConfig
}

// LoadFromEnv reads and validates application configuration exclusively from environment variables.
func LoadFromEnv() (*Config, error) {
	cfg := &Config{
		Zotero: ZoteroConfig{
			UserID:      envString("ZOTERO_ID"),
			APIKey:      envString("ZOTERO_KEY"),
			IncludePath: envCSV("ZOTERO_INCLUDE_PATH", nil),
			IgnorePath:  envCSV("ZOTERO_IGNORE_PATH", nil),
		},
		Source: SourceConfig{
			Arxiv: ArxivConfig{
				Categories: envCSV("ARXIV_CATEGORIES", nil),
			},
			Biorxiv: RxivCategoryConfig{
				Categories: envCSV("BIORXIV_CATEGORIES", defaultBiorxivCategories),
			},
			Medrxiv: RxivCategoryConfig{
				Categories: envCSV("MEDRXIV_CATEGORIES", nil),
			},
		},
		Email: EmailConfig{
			Sender:         envString("SMTP_SENDER"),
			Receiver:       envString("SMTP_RECEIVER"),
			SMTPServer:     envString("SMTP_SERVER"),
			SMTPUser:       envString("SMTP_USERNAME"),
			SenderPassword: envString("SMTP_PASSWORD"),
		},
		LLM: LLMConfig{
			APIKey:    envString("LLM_API_KEY"),
			Model:     envStringDefault("LLM_MODEL", "gemini-3.8-flash"),
			Language:  envStringDefault("LLM_LANGUAGE", "English"),
			MaxTokens: LLMMaxTokens,
		},
		Reranker: RerankerConfig{
			APIKey:    envString("EMBEDDING_API_KEY"),
			Model:     envStringDefault("EMBEDDING_MODEL", "gemini-embedding-2"),
			BatchSize: EmbeddingBatchSize,
		},
		Executor: ExecutorConfig{
			Sources: envCSVLower("SOURCES", []string{"biorxiv"}),
		},
	}

	var err error

	// Fallbacks
	if cfg.Email.SMTPUser == "" && cfg.Email.SenderPassword != "" {
		cfg.Email.SMTPUser = cfg.Email.Sender
	}
	if cfg.Reranker.APIKey == "" {
		cfg.Reranker.APIKey = cfg.LLM.APIKey
	}

	// Integers
	if cfg.Email.SMTPPort, err = envInt("SMTP_PORT", 587); err != nil {
		return nil, err
	}
	if cfg.Executor.LookbackDays, err = envInt("LOOKBACK_DAYS", 7); err != nil {
		return nil, err
	}
	if cfg.Executor.MaxPaperNum, err = envInt("MAX_PAPER_NUM", 100); err != nil {
		return nil, err
	}
	if cfg.Runtime.Port, err = envInt("PORT", 8080); err != nil {
		return nil, err
	}

	// Rate limits (explicit "0" disables a limit; unset uses embedded default)
	if cfg.LLM.RateLimit.RPM, err = envInt("LLM_RPM", 5); err != nil {
		return nil, err
	}
	if cfg.LLM.RateLimit.TPM, err = envInt("LLM_TPM", 250000); err != nil {
		return nil, err
	}
	if cfg.LLM.RateLimit.RPD, err = envInt("LLM_RPD", 20); err != nil {
		return nil, err
	}
	if cfg.Reranker.RateLimit.RPM, err = envInt("EMBEDDING_RPM", 100); err != nil {
		return nil, err
	}
	if cfg.Reranker.RateLimit.TPM, err = envInt("EMBEDDING_TPM", 30000); err != nil {
		return nil, err
	}
	if cfg.Reranker.RateLimit.RPD, err = envInt("EMBEDDING_RPD", 1000); err != nil {
		return nil, err
	}

	// Booleans
	if cfg.Source.Arxiv.IncludeCrossList, err = envBool("ARXIV_INCLUDE_CROSS_LIST", false); err != nil {
		return nil, err
	}
	if cfg.Executor.SendEmpty, err = envBool("SEND_EMPTY", false); err != nil {
		return nil, err
	}

	// Log level & timeout
	if cfg.Runtime.LogLevel, err = envLogLevel("LOG_LEVEL", slog.LevelInfo); err != nil {
		return nil, err
	}
	if cfg.Runtime.RunTimeout, err = envDuration("RUN_TIMEOUT", 55*time.Minute); err != nil {
		return nil, err
	}

	if err := validate(cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}

func validate(cfg *Config) error {
	if cfg.Zotero.UserID == "" {
		return fmt.Errorf("ZOTERO_ID is required")
	}
	if cfg.Zotero.APIKey == "" {
		return fmt.Errorf("ZOTERO_KEY is required")
	}
	if cfg.LLM.APIKey == "" {
		return fmt.Errorf("LLM_API_KEY is required")
	}

	if !debugtools.SuppressEmail() {
		if cfg.Email.SMTPServer == "" {
			return fmt.Errorf("SMTP_SERVER is required")
		}
		if cfg.Email.Sender == "" {
			return fmt.Errorf("SMTP_SENDER is required")
		}
		if cfg.Email.Receiver == "" {
			return fmt.Errorf("SMTP_RECEIVER is required")
		}
	}

	if cfg.Email.SMTPPort < 1 || cfg.Email.SMTPPort > 65535 {
		return fmt.Errorf("SMTP_PORT must be between 1 and 65535, got %d", cfg.Email.SMTPPort)
	}
	if cfg.Runtime.Port < 1 || cfg.Runtime.Port > 65535 {
		return fmt.Errorf("PORT must be between 1 and 65535, got %d", cfg.Runtime.Port)
	}
	if cfg.Executor.LookbackDays < 1 {
		return fmt.Errorf("LOOKBACK_DAYS must be >= 1, got %d", cfg.Executor.LookbackDays)
	}
	if cfg.Executor.MaxPaperNum < 0 {
		return fmt.Errorf("MAX_PAPER_NUM must be >= 0, got %d", cfg.Executor.MaxPaperNum)
	}
	if cfg.Runtime.RunTimeout <= 0 {
		return fmt.Errorf("RUN_TIMEOUT must be > 0, got %s", cfg.Runtime.RunTimeout)
	}

	for _, lim := range []struct {
		name string
		val  int
	}{
		{"LLM_RPM", cfg.LLM.RateLimit.RPM},
		{"LLM_TPM", cfg.LLM.RateLimit.TPM},
		{"LLM_RPD", cfg.LLM.RateLimit.RPD},
		{"EMBEDDING_RPM", cfg.Reranker.RateLimit.RPM},
		{"EMBEDDING_TPM", cfg.Reranker.RateLimit.TPM},
		{"EMBEDDING_RPD", cfg.Reranker.RateLimit.RPD},
	} {
		if lim.val < 0 {
			return fmt.Errorf("%s must be >= 0, got %d", lim.name, lim.val)
		}
	}

	if len(cfg.Executor.Sources) == 0 {
		return fmt.Errorf("SOURCES must specify at least one source (arxiv, biorxiv, medrxiv)")
	}
	for _, src := range cfg.Executor.Sources {
		switch src {
		case "arxiv":
			if len(cfg.Source.Arxiv.Categories) == 0 {
				return fmt.Errorf("ARXIV_CATEGORIES is required when SOURCES includes arxiv")
			}
		case "biorxiv":
			if len(cfg.Source.Biorxiv.Categories) == 0 {
				return fmt.Errorf("BIORXIV_CATEGORIES is required when SOURCES includes biorxiv")
			}
		case "medrxiv":
			if len(cfg.Source.Medrxiv.Categories) == 0 {
				return fmt.Errorf("MEDRXIV_CATEGORIES is required when SOURCES includes medrxiv")
			}
		default:
			return fmt.Errorf("unsupported source %q in SOURCES (allowed: arxiv, biorxiv, medrxiv)", src)
		}
	}

	return nil
}

func envString(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

func envStringDefault(key, def string) string {
	if v := envString(key); v != "" {
		return v
	}
	return def
}

func envCSV(key string, def []string) []string {
	raw, exists := os.LookupEnv(key)
	if !exists {
		if def == nil {
			return nil
		}
		out := make([]string, len(def))
		copy(out, def)
		return out
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func envCSVLower(key string, def []string) []string {
	items := envCSV(key, def)
	for i := range items {
		items[i] = strings.ToLower(items[i])
	}
	return items
}

func envInt(key string, def int) (int, error) {
	raw, exists := os.LookupEnv(key)
	if !exists || strings.TrimSpace(raw) == "" {
		return def, nil
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid integer for %s: %q", key, raw)
	}
	return v, nil
}

func envBool(key string, def bool) (bool, error) {
	raw, exists := os.LookupEnv(key)
	if !exists || strings.TrimSpace(raw) == "" {
		return def, nil
	}
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, fmt.Errorf("invalid boolean for %s: %q", key, raw)
	}
	return v, nil
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	raw, exists := os.LookupEnv(key)
	if !exists || strings.TrimSpace(raw) == "" {
		return def, nil
	}
	v, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid duration for %s: %q", key, raw)
	}
	return v, nil
}

func envLogLevel(key string, def slog.Level) (slog.Level, error) {
	raw := strings.ToLower(envString(key))
	if raw == "" {
		return def, nil
	}
	switch raw {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid LOG_LEVEL %q (allowed: debug, info, warn, error)", raw)
	}
}
