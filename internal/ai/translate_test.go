package ai

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func newAITranslateService(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	svc := New(st, make([]byte, 32), slog.Default())
	if err := svc.Save(context.Background(), true, server.URL, "test-model", "", false); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return svc
}

func TestTranslateLyrics(t *testing.T) {
	var body struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	svc := newAITranslateService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":
			"{\"translations\":[\"你好世界\",\"\"]}"}}]}`))
	})

	got, err := svc.TranslateLyrics(context.Background(), []string{"hello world", "已经中文"})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if len(got) != 2 || got[0] != "你好世界" || got[1] != "" {
		t.Fatalf("translations = %q", got)
	}
	if body.Model != "test-model" {
		t.Fatalf("model = %q", body.Model)
	}
	if len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[1].Role != "user" {
		t.Fatalf("messages = %+v", body.Messages)
	}
	if !strings.Contains(body.Messages[1].Content, `"hello world"`) {
		t.Fatalf("user payload = %q", body.Messages[1].Content)
	}
}

func TestTranslateLyricsLengthMismatch(t *testing.T) {
	svc := newAITranslateService(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":
			"{\"translations\":[\"只有一行\"]}"}}]}`))
	})
	if _, err := svc.TranslateLyrics(context.Background(), []string{"a", "b"}); err == nil {
		t.Fatal("expected a length mismatch error")
	}
}

func TestTranslateLyricsDisabled(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st, make([]byte, 32), slog.Default())
	if _, err := svc.TranslateLyrics(context.Background(), []string{"hello"}); err == nil {
		t.Fatal("expected the disabled model to be reported")
	}
}
