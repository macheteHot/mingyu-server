package apiv1

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSongSpectrogramUserRoute(t *testing.T) {
	env := newTestEnv(t)
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "ffmpeg")
	script := "#!/bin/sh\nfor a in \"$@\"; do last=\"$a\"; done\nprintf '\\211PNG\\r\\n\\032\\nFAKE' > \"$last\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// A regular (non-admin) user can request a spectrogram through /api/v1.
	bob, err := env.store.EnsureDevUser(t.Context(), "bob")
	if err != nil || bob.IsAdmin {
		t.Fatalf("bob = %+v, %v", bob, err)
	}
	token, _, err := env.auth.CreateToken(t.Context(), bob.ID, "spectrogram")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+token)
	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/spectrogram?v=123", nil, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("spectrogram as user = %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "image/png" ||
		!bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("spectrogram body = %q %q", rec.Header().Get("Content-Type"), rec.Body.Bytes())
	}

	// Cached output is served even after ffmpeg is unavailable.
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/spectrogram", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cached spectrogram as admin = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/songs/so-1/spectrogram", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("spectrogram without auth = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodGet, "/api/v1/songs/missing/spectrogram", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing song spectrogram = %d %s", rec.Code, rec.Body.String())
	}
}
