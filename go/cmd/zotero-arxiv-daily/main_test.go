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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHealthz(t *testing.T) {
	h := newHandler(func(context.Context) error { return nil }, time.Minute)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("body status = %q, want ok", body["status"])
	}
}

func TestTriggerSuccessAndError(t *testing.T) {
	hOK := newHandler(func(context.Context) error { return nil }, time.Minute)
	recOK := httptest.NewRecorder()
	hOK.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/", nil))
	if recOK.Code != http.StatusOK {
		t.Errorf("success status = %d, want 200", recOK.Code)
	}

	hErr := newHandler(func(context.Context) error { return errors.New("boom") }, time.Minute)
	recErr := httptest.NewRecorder()
	hErr.ServeHTTP(recErr, httptest.NewRequest(http.MethodPost, "/", nil))
	if recErr.Code != http.StatusInternalServerError {
		t.Errorf("error status = %d, want 500", recErr.Code)
	}
}

func TestTriggerOverlapReturnsConflict(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	h := newHandler(func(context.Context) error {
		close(started)
		<-release
		return nil
	}, time.Minute)

	done := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
		done <- rec.Code
	}()

	<-started

	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec2.Code != http.StatusConflict {
		t.Errorf("overlapping POST status = %d, want 409", rec2.Code)
	}

	close(release)
	if code := <-done; code != http.StatusOK {
		t.Errorf("first POST status = %d, want 200", code)
	}
}

func TestTriggerRejectsUnsupportedMethods(t *testing.T) {
	h := newHandler(func(context.Context) error { return nil }, time.Minute)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET / status = %d, want 405", rec.Code)
	}
}
