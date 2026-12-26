package ai

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func newAIUsageService(t *testing.T, handler http.HandlerFunc) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	svc := New(st, make([]byte, 32), slog.Default())
	if err := svc.Save(context.Background(), true, server.URL, "test-model", "sk-test", false); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return svc, st
}

func TestPublicSettingsUsageAndBalance(t *testing.T) {
	var sawKey bool
	svc, _ := newAIUsageService(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":
				"{\"translations\":[\"你好\"]}"}}],
				"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}}`))
		case "/user/balance":
			if r.Header.Get("Authorization") != "Bearer sk-test" {
				t.Errorf("balance auth = %q", r.Header.Get("Authorization"))
				sawKey = false
			} else {
				sawKey = true
			}
			_, _ = w.Write([]byte(`{"is_available":true,"balance_infos":[
				{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00",
				 "topped_up_balance":"100.00"}]}`))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	})

	if _, err := svc.TranslateLyrics(context.Background(), []string{"hello"}); err != nil {
		t.Fatalf("translate: %v", err)
	}

	pub, err := svc.PublicSettings(context.Background())
	if err != nil {
		t.Fatalf("public settings: %v", err)
	}
	if pub.Usage.Requests != 1 || pub.Usage.TotalTokens != 30 || pub.Usage.TodayRequests != 1 {
		t.Fatalf("usage = %+v", pub.Usage)
	}
	if pub.Usage.PromptTokens != 10 || pub.Usage.CompletionTokens != 20 {
		t.Fatalf("token split = %+v", pub.Usage)
	}
	if !pub.Balance.Supported || !pub.Balance.Available {
		t.Fatalf("balance = %+v", pub.Balance)
	}
	if pub.Balance.Currency != "CNY" || pub.Balance.Total != "110.00" ||
		pub.Balance.Granted != "10.00" || pub.Balance.ToppedUp != "100.00" {
		t.Fatalf("balance values = %+v", pub.Balance)
	}
	if !sawKey {
		t.Fatal("the balance request did not carry the API key")
	}
}

func TestBalanceUnsupportedProvider(t *testing.T) {
	svc, _ := newAIUsageService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user/balance" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{}"}}]}`))
	})
	pub, err := svc.PublicSettings(context.Background())
	if err != nil {
		t.Fatalf("public settings: %v", err)
	}
	if pub.Balance.Supported {
		t.Fatalf("balance should be unsupported: %+v", pub.Balance)
	}
	if !strings.Contains(pub.Balance.Error, "不支持") {
		t.Fatalf("balance error = %q", pub.Balance.Error)
	}
}

// A response without a usage block still counts the request.
func TestUsageCountsRequestsWithoutUsageBlock(t *testing.T) {
	svc, st := newAIUsageService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user/balance" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"translations\":[\"\"]}"}}]}`))
	})
	if _, err := svc.TranslateLyrics(context.Background(), []string{"hello"}); err != nil {
		t.Fatalf("translate: %v", err)
	}
	total, _, err := st.AIUsage(context.Background(), "")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if total.Requests != 1 || total.TotalTokens != 0 {
		t.Fatalf("usage = %+v", total)
	}
}

// The OpenRouter shape reports remaining credit through /key.
func TestOpenRouterBalance(t *testing.T) {
	svc, _ := newAIUsageService(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/balance":
			http.NotFound(w, r)
		case "/key":
			_, _ = w.Write([]byte(`{"data":{"usage":1.5,"limit":10,"limit_remaining":8.5}}`))
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	})
	// The service's base URL is the test server; make the OpenRouter host check
	// pass by querying providerBalance through a rewritten config.
	cfg, err := svc.Settings(context.Background())
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	balance := svc.openRouterBalance(context.Background(), cfg)
	if !balance.Supported || !balance.Available {
		t.Fatalf("balance = %+v", balance)
	}
	if balance.Currency != "USD" || balance.Total != "8.50" || balance.Spent != "1.50" || balance.Limit != "10.00" {
		t.Fatalf("balance = %+v", balance)
	}
}
