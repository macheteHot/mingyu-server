package apiv1

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	xwebp "golang.org/x/image/webp"
)

func makeTestCoverJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 100, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCoverImageQueryTransform(t *testing.T) {
	env := newTestEnv(t)
	if _, err := env.store.DB().Exec(`update track set locked = 1`); err != nil {
		t.Fatal(err)
	}
	src := makeTestCoverJPEG(t, 40, 20)
	if err := os.WriteFile(libraryfs.CoverPath(env.coversDir, "al-1"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	coverID := libraryfs.VersionedCoverID(env.coversDir, "al-1")

	// Width + format conversion.
	rec := env.request(t, http.MethodGet, "/api/v1/covers/"+coverID+"?width=20&format=webp", nil, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("webp cover = %d ct=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	img, err := xwebp.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode webp: %v", err)
	}
	if img.Bounds().Dx() != 20 || img.Bounds().Dy() != 10 {
		t.Fatalf("webp cover size = %v", img.Bounds().Size())
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
	cacheEntries, err := os.ReadDir(filepath.Join(env.cfg.AppDataPath(), "cache", "images"))
	if err != nil || len(cacheEntries) == 0 {
		t.Fatalf("variant cache entries = %v err=%v", cacheEntries, err)
	}

	// Accept header negotiates WebP when no explicit format query is present.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+coverID, nil,
		http.Header{"Accept": {"image/webp,image/*,*/*;q=0.8"}})
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" ||
		!bytes.Contains([]byte(rec.Header().Get("Vary")), []byte("Accept")) {
		t.Fatalf("Accept cover = %d ct=%q vary=%q", rec.Code, rec.Header().Get("Content-Type"),
			rec.Header().Get("Vary"))
	}
	if _, err := xwebp.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("decode negotiated cover: %v", err)
	}

	// AVIF output is supported as well.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+coverID+"?width=16&format=avif", nil, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/avif" {
		t.Fatalf("avif cover = %d ct=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	img, _, err = image.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil || img.Bounds().Dx() != 16 || img.Bounds().Dy() != 8 {
		t.Fatalf("avif cover size=%v err=%v", img.Bounds().Size(), err)
	}

	// Height only, keeping JPEG.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+coverID+"?height=10", nil, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("height cover = %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	img, _, err = image.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil || img.Bounds().Dx() != 20 || img.Bounds().Dy() != 10 {
		t.Fatalf("height cover size=%v err=%v", img.Bounds().Size(), err)
	}

	// Client sending format=jpeg for a JPEG source is a fast pass-through.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+coverID+"?format=jpeg", nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), src) {
		t.Fatalf("jpeg passthrough = %d equal=%v", rec.Code, bytes.Equal(rec.Body.Bytes(), src))
	}

	// Invalid transform params are rejected before serving.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+coverID+"?format=gif", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad format = %d %s", rec.Code, rec.Body.String())
	}

	// Signed media URLs can include transform params and still verify.
	rec = env.request(t, http.MethodPost, "/api/v1/media-url", MediaURLRequest{
		Kind: "cover", ID: coverID, Width: 24, Format: "webp",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("mint cover = %d %s", rec.Code, rec.Body.String())
	}
	var minted MediaURLResponse
	mediaTestDecodeJSON(t, rec, &minted)
	parsed, err := url.Parse(minted.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	if q.Get("width") != "24" || q.Get("format") != "webp" || q.Get("uid") == "" || q.Get("sig") == "" {
		t.Fatalf("signed query = %v", q)
	}
	sreq := httptest.NewRequest(http.MethodGet, parsed.RequestURI(), nil)
	srec := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(srec, sreq)
	if srec.Code != http.StatusOK || srec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("signed transformed cover = %d ct=%q", srec.Code, srec.Header().Get("Content-Type"))
	}
	img, err = xwebp.Decode(bytes.NewReader(srec.Body.Bytes()))
	if err != nil || img.Bounds().Dx() != 24 || img.Bounds().Dy() != 12 {
		t.Fatalf("signed cover size=%v err=%v", img.Bounds().Size(), err)
	}

	rec = env.request(t, http.MethodPost, "/api/v1/media-url", MediaURLRequest{
		Kind: "cover", ID: coverID, Width: 16, Format: "avif",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("mint avif cover = %d %s", rec.Code, rec.Body.String())
	}
	mediaTestDecodeJSON(t, rec, &minted)
	parsed, err = url.Parse(minted.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("format") != "avif" || parsed.Query().Get("width") != "16" {
		t.Fatalf("signed avif query = %v", parsed.Query())
	}

	for _, body := range []MediaURLRequest{
		{Kind: "cover", ID: coverID, Width: -1},
		{Kind: "cover", ID: coverID, Height: 5000},
		{Kind: "cover", ID: coverID, Format: "gif"},
	} {
		rec = env.request(t, http.MethodPost, "/api/v1/media-url", body, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid media-url %+v = %d %s", body, rec.Code, rec.Body.String())
		}
	}
}
