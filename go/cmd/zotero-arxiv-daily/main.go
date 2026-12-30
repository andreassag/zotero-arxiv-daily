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

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/config"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/executor"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	versionFlag := flag.Bool("version", false, "Print application version information and exit")
	onceFlag := flag.Bool("once", false, "Run the digest workflow once and exit instead of starting the HTTP server")
	flag.Parse()

	if *versionFlag {
		fmt.Printf("zotero-arxiv-daily version %s (commit %s, built at %s)\n", version, commit, date)
		return
	}

	cfg, err := config.LoadFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load configuration from environment: %v\n", err)
		os.Exit(1)
	}

	var handler slog.Handler
	handlerOpts := &slog.HandlerOptions{Level: cfg.Runtime.LogLevel}
	if *onceFlag {
		handler = slog.NewTextHandler(os.Stdout, handlerOpts)
	} else {
		// JSON logs integrate cleanly with Scaleway Cockpit log aggregation.
		handler = slog.NewJSONHandler(os.Stdout, handlerOpts)
	}
	slog.SetDefault(slog.New(handler))

	exec, err := executor.New(cfg)
	if err != nil {
		slog.Error("Failed to initialize executor", "error", err)
		os.Exit(1)
	}

	if *onceFlag {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		runCtx, cancel := context.WithTimeout(ctx, cfg.Runtime.RunTimeout)
		defer cancel()

		if err := exec.Run(runCtx); err != nil {
			slog.Error("Workflow execution failed", "error", err)
			os.Exit(1)
		}
		slog.Info("Workflow completed successfully")
		return
	}

	if err := runServer(cfg, exec.Run); err != nil {
		slog.Error("Server exited with error", "error", err)
		os.Exit(1)
	}
}

func newHandler(runner func(context.Context) error, runTimeout time.Duration) http.Handler {
	var running atomic.Bool
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "not_found"})
			return
		}
		if !running.CompareAndSwap(false, true) {
			writeJSON(w, http.StatusConflict, map[string]string{"status": "already_running"})
			return
		}
		defer running.Store(false)

		start := time.Now()
		runCtx, cancel := context.WithTimeout(r.Context(), runTimeout)
		defer cancel()

		slog.Info("Received digest trigger request")
		if err := runner(runCtx); err != nil {
			duration := time.Since(start)
			slog.Error("Workflow execution failed", "error", err, "duration_ms", duration.Milliseconds())
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"status":      "error",
				"error":       err.Error(),
				"duration_ms": duration.Milliseconds(),
			})
			return
		}

		duration := time.Since(start)
		slog.Info("Workflow completed successfully", "duration_ms", duration.Milliseconds())
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"duration_ms": duration.Milliseconds(),
		})
	})

	return mux
}

func runServer(cfg *config.Config, runner func(context.Context) error) error {
	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Runtime.Port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           newHandler(runner, cfg.Runtime.RunTimeout),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("Starting HTTP server", "addr", addr, "run_timeout", cfg.Runtime.RunTimeout.String())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
		slog.Info("Shutdown signal received; draining HTTP server")
		drainCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(drainCtx); err != nil {
			return fmt.Errorf("graceful shutdown failed: %w", err)
		}
		slog.Info("HTTP server shut down cleanly")
		return nil
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
