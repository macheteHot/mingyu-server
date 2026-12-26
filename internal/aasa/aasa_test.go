package aasa

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandlerServesConfiguredApps(t *testing.T) {
	h := Handler([]string{" TEAMID1234.com.example.mingyu ", "", "TEAMID1234.com.example.mingyu.mac"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, AppleAppSiteAssociationPath, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var doc Document
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	want := []string{"TEAMID1234.com.example.mingyu", "TEAMID1234.com.example.mingyu.mac"}
	if len(doc.WebCredentials.Apps) != len(want) {
		t.Fatalf("apps = %v, want %v", doc.WebCredentials.Apps, want)
	}
	for i := range want {
		if doc.WebCredentials.Apps[i] != want[i] {
			t.Fatalf("apps = %v, want %v", doc.WebCredentials.Apps, want)
		}
	}
}

func TestHandlerHeadOmitsBody(t *testing.T) {
	h := Handler([]string{"TEAMID1234.com.example.mingyu"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, AppleAppSiteAssociationPath, nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD status = %d body = %q", rec.Code, rec.Body.String())
	}
}

func TestHandlerUnconfigured(t *testing.T) {
	h := Handler([]string{" ", ""})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, AppleAppSiteAssociationPath, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
}

func TestHandlerRejectsPost(t *testing.T) {
	h := Handler([]string{"TEAMID1234.com.example.mingyu"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, AppleAppSiteAssociationPath, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
