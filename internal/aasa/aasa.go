// Package aasa serves the Apple App Site Association file used to associate
// the Apple apps with the server domain for native Passkey (WebAuthn) support.
package aasa

import (
	"encoding/json"
	"net/http"
	"strings"
)

// AppleAppSiteAssociationPath is the well-known location Apple fetches from the
// associated domain (https://<domain>/.well-known/apple-app-site-association).
const AppleAppSiteAssociationPath = "/.well-known/apple-app-site-association"

// Document is the minimal AASA payload for shared Web Credentials / Passkeys.
type Document struct {
	WebCredentials WebCredentials `json:"webcredentials"`
}

// WebCredentials lists the allowed application identifiers ("TeamID.BundleID").
type WebCredentials struct {
	Apps []string `json:"apps"`
}

// Handler returns an http.Handler for the Apple App Site Association endpoint.
// appIDs are trimmed and empty entries are ignored; when none remain the route
// answers 404 JSON instead of falling through to the SPA index.
func Handler(appIDs []string) http.Handler {
	clean := make([]string, 0, len(appIDs))
	for _, id := range appIDs {
		if id = strings.TrimSpace(id); id != "" {
			clean = append(clean, id)
		}
	}
	var body []byte
	if len(clean) > 0 {
		body, _ = json.Marshal(Document{
			WebCredentials: WebCredentials{Apps: clean},
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if len(body) == 0 {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				_, _ = w.Write([]byte(`{"error":"not_configured"}`))
			}
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(body)
		}
	})
}
