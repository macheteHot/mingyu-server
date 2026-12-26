// Package apidocs serves the self-contained API documentation viewer.
//
// The embedded openapi.json is a generated artifact (single source of truth is
// the Go source, not a hand-written spec). The viewer is a dependency-free
// static HTML/CSS/JS app that renders whatever OpenAPI 3.1 document is
// embedded at build time.
package apidocs

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed assets openapi.*
var content embed.FS

type asset struct {
	body        []byte
	contentType string
}

var (
	indexHTML []byte
	specJSON  []byte
	specYAML  []byte
	assets    map[string]asset
)

const rootPrefix = "/api/docs"

func init() {
	var err error
	indexHTML, err = content.ReadFile("assets/index.html")
	if err != nil {
		panic(fmt.Sprintf("apidocs: read index: %v", err))
	}
	specJSON, err = content.ReadFile("openapi.json")
	if err != nil {
		panic(fmt.Sprintf("apidocs: read openapi.json: %v", err))
	}
	// openapi.yaml is optional; the generator currently emits openapi.json only.
	if raw, err := content.ReadFile("openapi.yaml"); err == nil {
		specYAML = raw
	}
	assets = map[string]asset{}
	err = fs.WalkDir(content, "assets", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		raw, err := content.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "assets/")
		assets["/assets/"+rel] = asset{body: raw, contentType: contentTypeFor(rel)}
		return nil
	})
	if err != nil {
		panic(fmt.Sprintf("apidocs: walk assets: %v", err))
	}
}

func contentTypeFor(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	default:
		return "application/octet-stream"
	}
}

// Handler returns the HTTP handler for the API documentation viewer.
//
// It is designed to be mounted either with a prefix-stripping mux
// (http.StripPrefix("/api/docs/", apidocs.Handler())) or directly via
// mux.Handle("/api/docs/", apidocs.Handler()). Paths are handled both with and
// without the /api/docs prefix so either wiring works.
func Handler() http.Handler {
	return http.HandlerFunc(serveHTTP)
}

func serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET and HEAD are supported")
		return
	}

	p := r.URL.Path
	if p == "" {
		p = "/"
	}
	if p == rootPrefix {
		target := rootPrefix + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
		return
	}
	if strings.HasPrefix(p, rootPrefix+"/") {
		p = strings.TrimPrefix(p, rootPrefix)
	}

	if p == "/openapi.yaml" || p == "/openapi.yml" {
		if len(specYAML) == 0 {
			writeJSONError(w, http.StatusNotFound, "not_found", "openapi.yaml is not available")
			return
		}
		writeBytes(w, r, "application/yaml; charset=utf-8", specYAML)
		return
	}

	switch p {
	case "/", "/index.html":
		setHTMLHeaders(w)
		writeBytes(w, r, "text/html; charset=utf-8", indexHTML)
		return
	case "/openapi.json":
		setHTMLHeaders(w)
		writeBytes(w, r, "application/json; charset=utf-8", specJSON)
		return
	}

	// Assets are resolved from an explicit embedded map, never from the
	// filesystem, so traversal attempts simply miss.
	if !strings.Contains(p, "..") {
		if a, ok := assets[p]; ok {
			setHTMLHeaders(w)
			writeBytes(w, r, a.contentType, a.body)
			return
		}
	}

	writeJSONError(w, http.StatusNotFound, "not_found", "Documentation resource not found")
}

func setHTMLHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func writeBytes(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
			"details": nil,
		},
	})
}
