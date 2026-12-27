package apiv1

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

func TestMediaCoverVersionedCache(t *testing.T) {
	env := newTestEnv(t)
	if _, err := env.store.DB().Exec(`update track set locked = 1`); err != nil {
		t.Fatal(err)
	}
	want := "\xff\xd8\xff\xe0cover-al-1\xff\xd9"
	versioned := libraryfs.VersionedCoverID(env.coversDir, "al-1")
	if !strings.Contains(versioned, "~") {
		t.Fatalf("versioned cover id = %q", versioned)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/covers/"+versioned, nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("versioned cover = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("versioned Cache-Control = %q", got)
	}

	// Stale or unknown hashes serve the current file without an immutable cache.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/al-1~0000000000000000", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("stale versioned cover = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=60" {
		t.Fatalf("stale Cache-Control = %q", got)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/covers/al-1~nothex!", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("invalid versioned cover = %d %s", rec.Code, rec.Body.String())
	}

	// Versioned ids are accepted by media-url minting.
	rec = env.request(t, http.MethodPost, "/api/v1/media-url",
		MediaURLRequest{Kind: "cover", ID: versioned}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("mint versioned cover = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, "/api/v1/media-url",
		MediaURLRequest{Kind: "cover", ID: "al-1~bad"}, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("mint invalid version = %d %s", rec.Code, rec.Body.String())
	}

	// Replacing the file changes the version exposed by API DTOs.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	before := libDecode[Song](t, rec).CoverArt
	if before != versioned {
		t.Fatalf("song coverArt = %q want %q", before, versioned)
	}
	replacement := []byte("\xff\xd8\xff\xe0replacement-cover-al-1\xff\xd9")
	if err := os.WriteFile(libraryfs.CoverPath(env.coversDir, "al-1"), replacement, 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(libraryfs.CoverPath(env.coversDir, "al-1"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	after := libDecode[Song](t, rec).CoverArt
	if after == before || !strings.HasPrefix(after, "al-1~") {
		t.Fatalf("updated song coverArt = %q (before %q)", after, before)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+after, nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(replacement) ||
		rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("replacement cover = %d %q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
}
