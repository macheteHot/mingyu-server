package imagetransform

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	xwebp "golang.org/x/image/webp"
)

func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 17), G: uint8(y * 23), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testPNG(t *testing.T, w, h int, alpha bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	a := uint8(255)
	if alpha {
		a = 128
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: uint8(y * 40), B: uint8(x * 30), A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeImage(t *testing.T, data []byte) (image.Image, string) {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode transformed image: %v", err)
	}
	return img, format
}

func TestParseOptions(t *testing.T) {
	cases := []struct {
		query   string
		want    Options
		wantErr bool
	}{
		{"width=120&height=80&format=webp", Options{Width: 120, Height: 80, Format: "webp"}, false},
		{"w=64&h=32&fmt=JPG", Options{Width: 64, Height: 32, Format: "jpeg"}, false},
		{"format=png", Options{Format: "png"}, false},
		{"format=avif", Options{Format: "avif"}, false},
		{"", Options{}, false},
		{"width=0", Options{}, true},
		{"width=-1", Options{}, true},
		{"height=4097", Options{}, true},
		{"width=abc", Options{}, true},
		{"format=gif", Options{}, true},
		{"w=10&width=20", Options{Width: 20}, false},
	}
	for _, tc := range cases {
		q, _ := url.ParseQuery(tc.query)
		got, err := ParseOptions(q)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseOptions(%q) err=%v wantErr=%v", tc.query, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseOptions(%q) = %+v, want %+v", tc.query, got, tc.want)
		}
	}
}

func TestNegotiateAcceptFormat(t *testing.T) {
	cases := []struct {
		accept string
		src    string
		want   string
	}{
		{"image/avif,image/webp,image/apng,image/*,*/*;q=0.8", "jpeg", "avif"},
		{"image/webp,image/*,*/*;q=0.8", "jpeg", "webp"},
		{"image/avif;q=0.5,image/webp;q=0.8,*/*;q=0.7", "jpeg", "webp"},
		{"image/webp;q=0,image/avif;q=0,*/*;q=1", "jpeg", ""},
		{"image/*", "jpeg", ""},
		{"*/*", "jpeg", ""},
		{"", "jpeg", ""},
		{"image/png", "jpeg", ""},
		{"image/avif;q=0.2,*/*;q=0.8", "jpeg", ""},
		{"image/avif,image/webp,image/*,*/*;q=0.8", "png", "avif"},
	}
	for _, tc := range cases {
		if got := negotiateAcceptFormat(tc.accept, tc.src); got != tc.want {
			t.Errorf("negotiateAcceptFormat(%q, %q) = %q, want %q", tc.accept, tc.src, got, tc.want)
		}
	}
}

func TestMiddlewareAcceptNegotiation(t *testing.T) {
	src := testJPEG(t, 40, 20)
	h := &imageHandler{data: src, contentType: "image/jpeg"}
	handler := Middleware(h)

	// Accept acts as a fallback when no explicit format query is present.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/image", nil)
	req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("Accept webp = %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept") {
		t.Fatalf("Vary = %q, want Accept", rec.Header().Get("Vary"))
	}
	if _, err := xwebp.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("decode negotiated webp: %v", err)
	}

	// Explicit format wins over Accept and does not need Vary: Accept.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/image?format=jpeg", nil)
	req.Header.Set("Accept", "image/avif,image/webp")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!bytes.Equal(rec.Body.Bytes(), src) {
		t.Fatalf("explicit format with Accept = %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Vary") != "" {
		t.Fatalf("explicit format Vary = %q, want empty", rec.Header().Get("Vary"))
	}

	// Accept q=0 does not trigger negotiation.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/image", nil)
	req.Header.Set("Accept", "image/webp;q=0,*/*;q=1")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!bytes.Equal(rec.Body.Bytes(), src) {
		t.Fatalf("Accept q=0 = %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// Accept negotiation combines with explicit resize dimensions.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/image?width=20", nil)
	req.Header.Set("Accept", "image/webp,image/*,*/*;q=0.8")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" ||
		!strings.Contains(rec.Header().Get("Vary"), "Accept") {
		t.Fatalf("width + Accept = %d ct=%q vary=%q", rec.Code, rec.Header().Get("Content-Type"),
			rec.Header().Get("Vary"))
	}
	img, _ := decodeImage(t, rec.Body.Bytes())
	if img.Bounds().Dx() != 20 || img.Bounds().Dy() != 10 {
		t.Fatalf("width + Accept size = %v", img.Bounds().Size())
	}
}

func TestTransformResizeAndFormats(t *testing.T) {
	src := testJPEG(t, 40, 20)
	if _, format := decodeImage(t, src); format != "jpeg" {
		t.Fatalf("source format = %q", format)
	}

	res, err := Transform(src, "image/jpeg", Options{Width: 20})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Format != "jpeg" || res.ContentType != "image/jpeg" {
		t.Fatalf("width result = %+v", res)
	}
	img, _ := decodeImage(t, res.Data)
	if got := img.Bounds().Size(); got.X != 20 || got.Y != 10 {
		t.Fatalf("width-only size = %v, want 20x10", got)
	}

	res, err = Transform(src, "image/jpeg", Options{Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	img, _ = decodeImage(t, res.Data)
	if got := img.Bounds().Size(); got.X != 20 || got.Y != 10 {
		t.Fatalf("height-only size = %v, want 20x10", got)
	}

	// Width and height define a bounding box; aspect ratio is preserved.
	res, err = Transform(src, "image/jpeg", Options{Width: 30, Height: 30})
	if err != nil {
		t.Fatal(err)
	}
	img, _ = decodeImage(t, res.Data)
	if got := img.Bounds().Size(); got.X != 30 || got.Y != 15 {
		t.Fatalf("fit size = %v, want 30x15", got)
	}

	res, err = Transform(src, "image/jpeg", Options{Format: "webp"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ContentType != "image/webp" || res.Format != "webp" {
		t.Fatalf("webp result = %+v", res)
	}
	if !bytes.HasPrefix(res.Data, []byte("RIFF")) || !bytes.Contains(res.Data[:16], []byte("WEBP")) {
		t.Fatalf("webp header = % x", res.Data[:min(16, len(res.Data))])
	}
	if _, err := xwebp.Decode(bytes.NewReader(res.Data)); err != nil {
		t.Fatalf("decode webp: %v", err)
	}

	res, err = Transform(src, "image/jpeg", Options{Format: "avif", Width: 12})
	if err != nil {
		t.Fatal(err)
	}
	if res.ContentType != "image/avif" || res.Format != "avif" {
		t.Fatalf("avif result = %+v", res)
	}
	if len(res.Data) < 12 || string(res.Data[4:12]) != "ftypavif" {
		t.Fatalf("avif header = % x", res.Data[:min(32, len(res.Data))])
	}
	img, format := decodeImage(t, res.Data)
	if format != "avif" || img.Bounds().Dx() != 12 || img.Bounds().Dy() != 6 {
		t.Fatalf("avif decode format=%q size=%v", format, img.Bounds().Size())
	}

	res, err = Transform(src, "image/jpeg", Options{Format: "png", Width: 8})
	if err != nil {
		t.Fatal(err)
	}
	if res.ContentType != "image/png" {
		t.Fatalf("png content type = %q", res.ContentType)
	}
	img, format = decodeImage(t, res.Data)
	if format != "png" || img.Bounds().Dx() != 8 || img.Bounds().Dy() != 4 {
		t.Fatalf("png result format=%q size=%v", format, img.Bounds().Size())
	}

	// Same format without dimensions is a byte-for-byte pass-through.
	res, err = Transform(src, "image/jpeg", Options{Format: "jpeg"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || !bytes.Equal(res.Data, src) {
		t.Fatalf("noop transform changed=%v dataEqual=%v", res.Changed, bytes.Equal(res.Data, src))
	}

	// Transparent PNG converted to JPEG must still encode.
	res, err = Transform(testPNG(t, 6, 4, true), "image/png", Options{Format: "jpeg"})
	if err != nil {
		t.Fatal(err)
	}
	img, format = decodeImage(t, res.Data)
	if format != "jpeg" || img.Bounds().Dx() != 6 || img.Bounds().Dy() != 4 {
		t.Fatalf("alpha png -> jpeg format=%q size=%v", format, img.Bounds().Size())
	}

	// Transparent PNG converted to AVIF goes through the pure-Go fallback.
	res, err = Transform(testPNG(t, 6, 4, true), "image/png", Options{Format: "avif"})
	if err != nil {
		t.Fatal(err)
	}
	img, format = decodeImage(t, res.Data)
	if format != "avif" || img.Bounds().Dx() != 6 || img.Bounds().Dy() != 4 {
		t.Fatalf("alpha png -> avif format=%q size=%v", format, img.Bounds().Size())
	}
}

type imageHandler struct {
	data        []byte
	contentType string
	status      int
	headCalls   int
}

func (h *imageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		h.headCalls++
	}
	w.Header().Set("Content-Type", h.contentType)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	if h.status != 0 {
		w.WriteHeader(h.status)
	}
	if r.Method != http.MethodHead {
		_, _ = w.Write(h.data)
	}
}

func TestMiddlewareTransformsImageGETAndHEAD(t *testing.T) {
	src := testJPEG(t, 40, 20)
	h := &imageHandler{data: src, contentType: "image/jpeg"}
	handler := Middleware(h)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/image?width=20&format=webp", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("GET = %d ct=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	img, format := decodeImage(t, rec.Body.Bytes())
	if format != "webp" || img.Bounds().Dx() != 20 || img.Bounds().Dy() != 10 {
		t.Fatalf("GET webp format=%q size=%v", format, img.Bounds().Size())
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=3600" {
		t.Fatalf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("content-length = %q body=%d", rec.Header().Get("Content-Length"), rec.Body.Len())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || strings.HasPrefix(etag, `"`) == false {
		t.Fatalf("etag = %q", etag)
	}

	// Conditional request with the transformed ETag returns 304.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/image?width=20&format=webp", nil)
	req.Header.Set("If-None-Match", etag)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("conditional = %d %q", rec.Code, rec.Body.String())
	}

	// Range works on the transformed representation.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/image?width=20&format=webp", nil)
	req.Header.Set("Range", "bytes=0-3")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.Len() != 4 {
		t.Fatalf("range = %d len=%d", rec.Code, rec.Body.Len())
	}

	// HEAD returns transformed headers and no body.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodHead, "/image?width=20&format=webp", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("HEAD = %d ct=%q body=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	if rec.Header().Get("Content-Length") == "0" || rec.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD content-length = %q", rec.Header().Get("Content-Length"))
	}
}

func TestMiddlewareWithCacheReusesTransformedVariant(t *testing.T) {
	src := testJPEG(t, 40, 20)
	h := &imageHandler{data: src, contentType: "image/jpeg"}
	cacheDir := t.TempDir()
	handler := MiddlewareWithCache(h, cacheDir)
	target := "/image?width=20&format=webp"

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("first GET = %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".webp") {
		t.Fatalf("cache entries = %v err=%v", entries, err)
	}
	cachePath := filepath.Join(cacheDir, entries[0].Name())
	sentinel := []byte("cached-image-sentinel")
	if err := os.WriteFile(cachePath, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}

	// Second identical request must read the cached entry instead of encoding.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), sentinel) {
		t.Fatalf("cached GET = %d body=%q", rec.Code, rec.Body.String())
	}

	// A changed source image hashes to a new entry and is encoded again.
	h.data = testPNG(t, 40, 20, false)
	h.contentType = "image/png"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" ||
		bytes.Equal(rec.Body.Bytes(), sentinel) {
		t.Fatalf("changed source GET = %d ct=%q eq=%v", rec.Code, rec.Header().Get("Content-Type"),
			bytes.Equal(rec.Body.Bytes(), sentinel))
	}
	if _, err := xwebp.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("changed source webp decode: %v", err)
	}
	entries, err = os.ReadDir(cacheDir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("cache entries after source change = %v err=%v", entries, err)
	}
}

func TestCleanupVariantDirCapsSize(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for i, name := range []string{"old.jpg", "mid.jpg", "new.jpg"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 10), 0o644); err != nil {
			t.Fatal(err)
		}
		stamp := now.Add(time.Duration(i-3) * time.Hour)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	cleanupVariantDir(dir, now, 20)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries after cleanup = %v, want 2", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.jpg")); !os.IsNotExist(err) {
		t.Fatalf("oldest entry was not evicted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.jpg")); err != nil {
		t.Fatalf("newest entry removed: %v", err)
	}
}

func TestMiddlewarePassThroughAndErrors(t *testing.T) {
	src := testJPEG(t, 40, 20)
	h := &imageHandler{data: src, contentType: "image/jpeg"}
	handler := Middleware(h)

	// Invalid image query returns 400 JSON.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/image?width=0", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid width = %d %s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.Error.Code != "validation_failed" {
		t.Fatalf("error body = %q err=%v", rec.Body.String(), err)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodHead, "/image?format=gif", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || rec.Body.Len() != 0 {
		t.Fatalf("HEAD invalid format = %d body=%d", rec.Code, rec.Body.Len())
	}

	// Requests without transform params never get buffered or altered.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/image", nil)
	req.Header.Set("If-None-Match", `"original"`)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), src) {
		t.Fatalf("plain GET = %d equal=%v", rec.Code, bytes.Equal(rec.Body.Bytes(), src))
	}

	// Non-image responses (even with a format query) pass through unchanged.
	jsonHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	rec = httptest.NewRecorder()
	Middleware(jsonHandler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/browse?format=flac", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` {
		t.Fatalf("non-image = %d %q", rec.Code, rec.Body.String())
	}

	// Non-200 image responses pass through without decoding.
	missing := &imageHandler{contentType: "application/json", data: []byte(`{"error":"missing"}`), status: http.StatusNotFound}
	rec = httptest.NewRecorder()
	Middleware(missing).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/image?width=10", nil))
	if rec.Code != http.StatusNotFound || rec.Body.String() != `{"error":"missing"}` {
		t.Fatalf("404 pass-through = %d %q", rec.Code, rec.Body.String())
	}

	// Corrupt image bytes fall back to the original response.
	corrupt := &imageHandler{contentType: "image/jpeg", data: []byte("\xff\xd8\xff\xe0not-a-jpeg\xff\xd9")}
	rec = httptest.NewRecorder()
	Middleware(corrupt).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/image?width=10&format=webp", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!bytes.Equal(rec.Body.Bytes(), corrupt.data) {
		t.Fatalf("corrupt fallback = %d ct=%q eq=%v", rec.Code, rec.Header().Get("Content-Type"),
			bytes.Equal(rec.Body.Bytes(), corrupt.data))
	}
}
