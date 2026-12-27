package ai

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestChatRetriesTransientErrorsWithBackoff(t *testing.T) {
	oldDelay := modelRetryBaseDelay
	modelRetryBaseDelay = 5 * time.Millisecond
	defer func() { modelRetryBaseDelay = oldDelay }()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n < 3 {
			http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": "ok"}}},
			"usage":   map[string]int{"prompt_tokens": 2, "completion_tokens": 1, "total_tokens": 3},
		})
	}))
	defer srv.Close()

	svc := New(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.client = srv.Client()
	content, err := svc.chat(context.Background(), Settings{BaseURL: srv.URL, Model: "m"}, map[string]any{"model": "m"})
	if err != nil || content != "ok" {
		t.Fatalf("chat = %q, %v", content, err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want 3", calls.Load())
	}
}

func TestChatRetriesAttemptTimeout(t *testing.T) {
	oldTimeout := modelAttemptTimeout
	oldDelay := modelRetryBaseDelay
	modelAttemptTimeout = 30 * time.Millisecond
	modelRetryBaseDelay = 5 * time.Millisecond
	defer func() {
		modelAttemptTimeout = oldTimeout
		modelRetryBaseDelay = oldDelay
	}()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			time.Sleep(150 * time.Millisecond)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": "recovered"}}},
		})
	}))
	defer srv.Close()

	svc := New(nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.client = srv.Client()
	content, err := svc.chat(context.Background(), Settings{BaseURL: srv.URL, Model: "m"}, map[string]any{"model": "m"})
	if err != nil || content != "recovered" {
		t.Fatalf("chat = %q, %v", content, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
}
