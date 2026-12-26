package ai

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestModelsFromForm(t *testing.T) {
	s, _ := newAIUsageService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer form-key" {
			http.Error(w, "private provider error", 401)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"z"},{"id":" a "},{"id":"z"},{"id":""}]}`))
	})
	ctx := t.Context()
	stored, _ := s.Settings(ctx)
	url := stored.BaseURL + "/v1/"
	ids, err := s.ListModels(ctx, s.ResolveSettings(ctx, url, "", "form-key"))
	if err != nil || !slices.Equal(ids, []string{"a", "z"}) {
		t.Fatalf("%v, %v", ids, err)
	}
	if s.ResolveSettings(ctx, stored.BaseURL+"/", "", "").APIKey != "sk-test" {
		t.Fatal("lost stored key")
	}
	changed := s.ResolveSettings(ctx, url, "", "")
	if changed.APIKey != "" {
		t.Fatal("stored key reused for a different endpoint")
	}
	if _, err := s.ListModels(ctx, changed); err == nil || strings.Contains(err.Error(), "private provider error") {
		t.Fatalf("unexpected provider error: %v", err)
	}
	if err := s.Save(ctx, true, url, "custom", "", false); err != nil {
		t.Fatal(err)
	}
	saved, _ := s.Settings(ctx)
	if saved.APIKey != "" || saved.Model != "custom" {
		t.Fatal("incorrect settings after switching endpoint")
	}
}
