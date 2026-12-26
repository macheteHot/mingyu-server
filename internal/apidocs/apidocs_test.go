package apidocs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestHandlerIndexAndAssets(t *testing.T) {
	h := Handler()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("GET / Content-Type = %q, want text/html", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("GET / Cache-Control = %q, want no-cache", cc)
	}
	if xcto := rec.Header().Get("X-Content-Type-Options"); xcto != "nosniff" {
		t.Fatalf("GET / X-Content-Type-Options = %q, want nosniff", xcto)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "./assets/app.js") || !strings.Contains(body, "./assets/styles.css") {
		t.Fatalf("index HTML does not reference embedded viewer assets")
	}
	// The page must be self-contained: no external CDN/network assets.
	if regexp.MustCompile(`(?i)(src|href)\s*=\s*["']https?://`).MatchString(body) {
		t.Fatalf("index HTML references an external network asset")
	}

	// Every local asset referenced by the page must be served.
	refs := regexp.MustCompile(`\./(assets/[A-Za-z0-9._-]+)`).FindAllStringSubmatch(body, -1)
	if len(refs) == 0 {
		t.Fatalf("index HTML should reference at least one ./assets/ file")
	}
	for _, m := range refs {
		path := "/" + m[1]
		areq := httptest.NewRequest(http.MethodGet, path, nil)
		arec := httptest.NewRecorder()
		h.ServeHTTP(arec, areq)
		if arec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, arec.Code)
		}
		if arec.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", path)
		}
	}

	cases := []struct {
		path string
		want string
		body string
	}{
		{"/assets/styles.css", "text/css; charset=utf-8", "--bg"},
		{"/assets/app.js", "text/javascript; charset=utf-8", "openapi.json"},
		{"/index.html", "text/html; charset=utf-8", "API Documentation"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != tc.want {
			t.Fatalf("GET %s Content-Type = %q, want %q", tc.path, ct, tc.want)
		}
		if !strings.Contains(rec.Body.String(), tc.body) {
			t.Fatalf("GET %s body missing %q", tc.path, tc.body)
		}
	}
}

func TestHandlerOpenAPISpec(t *testing.T) {
	h := Handler()

	req := httptest.NewRequest(http.MethodGet, "/openapi.json", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("GET /openapi.json Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("GET /openapi.json Cache-Control = %q, want no-cache", cc)
	}

	var spec map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("embedded openapi.json is not valid JSON: %v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Fatalf("openapi = %v, want 3.1.0", spec["openapi"])
	}
	if _, ok := spec["paths"].(map[string]any); !ok {
		t.Fatalf("paths must be a JSON object, got %T", spec["paths"])
	}
	info, ok := spec["info"].(map[string]any)
	if !ok {
		t.Fatalf("info must be a JSON object")
	}
	if title, _ := info["title"].(string); title == "" {
		t.Fatalf("info.title must be non-empty")
	}
	gen, _ := spec["x-generated"].(string)
	if !strings.Contains(strings.ToUpper(gen), "GENERATED") {
		t.Fatalf("spec must carry a clear generated header in x-generated, got %q", gen)
	}

	// /openapi.yaml is optional and only served when embedded.
	_, yamlErr := content.ReadFile("openapi.yaml")
	yreq := httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil)
	yrec := httptest.NewRecorder()
	h.ServeHTTP(yrec, yreq)
	if yamlErr == nil {
		if yrec.Code != http.StatusOK {
			t.Fatalf("GET /openapi.yaml status = %d, want 200", yrec.Code)
		}
		if ct := yrec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/yaml") {
			t.Fatalf("GET /openapi.yaml Content-Type = %q, want application/yaml", ct)
		}
		if yrec.Body.Len() == 0 {
			t.Fatalf("GET /openapi.yaml returned empty body")
		}
	} else if yrec.Code != http.StatusNotFound {
		t.Fatalf("GET /openapi.yaml without embedded yaml status = %d, want 404", yrec.Code)
	}
}

func TestHandlerMethodsAndErrors(t *testing.T) {
	h := Handler()

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		req := httptest.NewRequest(method, "/openapi.json", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /openapi.json status = %d, want 405", method, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Fatalf("%s /openapi.json Allow = %q, want GET, HEAD", method, allow)
		}
	}

	// HEAD returns headers without a body.
	hreq := httptest.NewRequest(http.MethodHead, "/openapi.json", nil)
	hrec := httptest.NewRecorder()
	h.ServeHTTP(hrec, hreq)
	if hrec.Code != http.StatusOK {
		t.Fatalf("HEAD /openapi.json status = %d, want 200", hrec.Code)
	}
	if hrec.Body.Len() != 0 {
		t.Fatalf("HEAD /openapi.json body length = %d, want 0", hrec.Body.Len())
	}
	if hrec.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD /openapi.json missing Content-Length")
	}
	if ct := hrec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("HEAD /openapi.json Content-Type = %q", ct)
	}

	// Unknown paths and traversal attempts are 404 JSON errors.
	for _, path := range []string{"/nope", "/assets/../openapi.json", "/assets/%2e%2e/openapi.json", "/assets/missing.js"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, rec.Code)
		}
		var env struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("GET %s error body is not JSON: %v", path, err)
		}
		if env.Error.Code != "not_found" {
			t.Fatalf("GET %s error.code = %q, want not_found", path, env.Error.Code)
		}
	}
}

func TestHandlerPrefixMounting(t *testing.T) {
	// Defensive handling when the handler sees the full /api/docs prefix.
	h := Handler()
	cases := []struct {
		path     string
		wantCode int
	}{
		{"/api/docs/", http.StatusOK},
		{"/api/docs/index.html", http.StatusOK},
		{"/api/docs/openapi.json", http.StatusOK},
		{"/api/docs/assets/app.js", http.StatusOK},
		{"/api/docs/assets/styles.css", http.StatusOK},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Fatalf("GET %s status = %d, want %d", tc.path, rec.Code, tc.wantCode)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/docs", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("GET /api/docs status = %d, want 301", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/docs/" {
		t.Fatalf("GET /api/docs Location = %q, want /api/docs/", loc)
	}

	// Standard prefix-stripped mounting via StripPrefix works as well.
	stripped := http.StripPrefix("/api/docs/", h)
	req = httptest.NewRequest(http.MethodGet, "/api/docs/", nil)
	rec = httptest.NewRecorder()
	stripped.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("StripPrefix GET /api/docs/ status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "assets/app.js") {
		t.Fatalf("StripPrefix GET /api/docs/ did not serve index HTML")
	}
}
