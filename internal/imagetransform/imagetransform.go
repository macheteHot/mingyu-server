// Package imagetransform implements global on-the-fly resizing and format
// conversion for raster images served by the server. Clients opt in with
// width/height/format query parameters; requests without those parameters are
// passed through untouched.
package imagetransform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/webp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// MaxDimension caps a single requested side so one URL cannot force a huge
	// allocation. It is large enough for the 2800px spectrogram card and for
	// high-resolution covers rendered on large displays.
	MaxDimension = 4096

	jpegQuality = 88
	webpQuality = 85
)

// Options are the normalized transformation parameters from the query string.
type Options struct {
	Width  int
	Height int
	Format string // "", "jpeg", "png", "webp" or "avif"
}

// IsZero reports whether the request asks for no transformation.
func (o Options) IsZero() bool {
	return o.Width == 0 && o.Height == 0 && o.Format == ""
}

// HasTransformQuery reports whether the query contains any recognized
// transformation parameter. It is intentionally cheap and does not validate
// values, because non-image API endpoints also use a "format" query parameter
// (for example audio format filters).
func HasTransformQuery(q url.Values) bool {
	for _, key := range []string{"width", "w", "height", "h", "format", "fmt"} {
		if _, ok := q[key]; ok {
			return true
		}
	}
	return false
}

func firstQueryValue(q url.Values, keys ...string) (string, bool) {
	for _, key := range keys {
		if vals, ok := q[key]; ok && len(vals) > 0 {
			return strings.TrimSpace(vals[0]), true
		}
	}
	return "", false
}

type acceptRange struct {
	typ   string
	sub   string
	q     float64
	spec  int
	order int
}

func parseAcceptHeader(header string) []acceptRange {
	if strings.TrimSpace(header) == "" {
		return nil
	}
	var out []acceptRange
	order := 0
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		segments := strings.Split(part, ";")
		mediaType := strings.ToLower(strings.TrimSpace(segments[0]))
		typ, sub, ok := strings.Cut(mediaType, "/")
		if !ok || strings.TrimSpace(typ) == "" || strings.TrimSpace(sub) == "" {
			continue
		}
		typ = strings.TrimSpace(typ)
		sub = strings.TrimSpace(sub)
		q := 1.0
		for _, param := range segments[1:] {
			key, value, ok := strings.Cut(param, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && parsed >= 0 && parsed <= 1 {
				q = parsed
			} else {
				q = 0
			}
		}
		if q <= 0 {
			continue
		}
		spec := 0
		if typ == "image" && sub != "*" {
			spec = 2
		} else if typ == "image" && sub == "*" {
			spec = 1
		} else if typ == "*" && sub == "*" {
			spec = 0
		} else {
			continue
		}
		out = append(out, acceptRange{typ: typ, sub: sub, q: q, spec: spec, order: order})
		order++
	}
	return out
}

// AcceptWantsNegotiation reports whether an Accept header explicitly asks for
// AVIF or WebP, i.e. whether the middleware should inspect the response even
// without an explicit width/height/format query.
func AcceptWantsNegotiation(header string) bool {
	for _, r := range parseAcceptHeader(header) {
		if r.typ == "image" && (r.sub == "avif" || r.sub == "webp") && r.q > 0 {
			return true
		}
	}
	return false
}

func matchAccept(ranges []acceptRange, format string) (q float64, spec int, order int, found bool) {
	sub := format
	if format == "jpeg" {
		sub = "jpeg"
	}
	bestSpec := -1
	for _, r := range ranges {
		matchSpec := -1
		if r.typ == "image" && (r.sub == sub || (format == "jpeg" && r.sub == "jpg")) {
			matchSpec = 2
		} else if r.typ == "image" && r.sub == "*" {
			matchSpec = 1
		} else if r.typ == "*" && r.sub == "*" {
			matchSpec = 0
		}
		if matchSpec < 0 {
			continue
		}
		if matchSpec > bestSpec {
			bestSpec = matchSpec
			q, spec, order, found = r.q, r.spec, r.order, true
		}
	}
	return q, spec, order, found
}

// negotiateAcceptFormat picks the best accepted output format among the source
// format and the modern formats we can encode. It returns "" when the source
// format remains the best/only choice or nothing matches, so no conversion is
// needed.
func negotiateAcceptFormat(header, srcFormat string) string {
	if srcFormat == "" {
		return ""
	}
	ranges := parseAcceptHeader(header)
	if len(ranges) == 0 {
		return ""
	}
	candidates := []string{srcFormat}
	for _, candidate := range []string{"avif", "webp"} {
		if candidate != srcFormat {
			candidates = append(candidates, candidate)
		}
	}
	bestFormat := ""
	bestQ := 0.0
	bestSpec := -1
	bestOrder := int(^uint(0) >> 1)
	for _, candidate := range candidates {
		q, spec, order, found := matchAccept(ranges, candidate)
		if !found || q <= 0 {
			continue
		}
		better := false
		switch {
		case bestFormat == "":
			better = true
		case q > bestQ:
			better = true
		case q == bestQ && spec > bestSpec:
			better = true
		case q == bestQ && spec == bestSpec && order < bestOrder:
			better = true
		}
		if better {
			bestFormat, bestQ, bestSpec, bestOrder = candidate, q, spec, order
		}
	}
	if bestFormat == "" || bestFormat == srcFormat {
		return ""
	}
	return bestFormat
}

func appendVary(h http.Header, token string) {
	for _, value := range h.Values("Vary") {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

func parseDimension(q url.Values, keys ...string) (int, error) {
	raw, ok := firstQueryValue(q, keys...)
	if !ok || raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 || n > MaxDimension {
		return 0, fmt.Errorf("%s must be an integer between 1 and %d", keys[0], MaxDimension)
	}
	return n, nil
}

// ParseOptions validates and normalizes width/height/format query parameters.
func ParseOptions(q url.Values) (Options, error) {
	var opts Options
	var err error
	if opts.Width, err = parseDimension(q, "width", "w"); err != nil {
		return Options{}, err
	}
	if opts.Height, err = parseDimension(q, "height", "h"); err != nil {
		return Options{}, err
	}
	rawFormat, ok := firstQueryValue(q, "format", "fmt")
	if ok && rawFormat != "" {
		format, ok := normalizeFormat(rawFormat)
		if !ok {
			return Options{}, errors.New("format must be jpeg, jpg, png, webp or avif")
		}
		opts.Format = format
	}
	return opts, nil
}

// NormalizeFormat maps accepted user-facing format names to their canonical
// name and MIME type. An empty format means "keep the source format".
func NormalizeFormat(raw string) (string, string, bool) {
	format, ok := normalizeFormat(raw)
	if !ok {
		return "", "", false
	}
	if format == "" {
		return "", "", true
	}
	contentType := "image/" + format
	if format == "jpeg" {
		contentType = "image/jpeg"
	}
	return format, contentType, true
}

func normalizeFormat(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", true
	case "jpg", "jpeg":
		return "jpeg", true
	case "png":
		return "png", true
	case "webp":
		return "webp", true
	case "avif":
		return "avif", true
	default:
		return "", false
	}
}

func sourceFormat(contentType string) string {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mt = strings.TrimSpace(strings.ToLower(contentType))
	}
	switch mt {
	case "image/jpeg", "image/jpg":
		return "jpeg"
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/avif":
		return "avif"
	default:
		return ""
	}
}

func isTransformableImage(contentType string) bool {
	return sourceFormat(contentType) != ""
}

// Result is the transformed image plus its metadata.
type Result struct {
	Data        []byte
	ContentType string
	Format      string
	Width       int
	Height      int
	Changed     bool
}

func targetSize(srcW, srcH, width, height int) (int, int) {
	if width == 0 && height == 0 {
		return srcW, srcH
	}
	if width > 0 && height == 0 {
		h := int(math.Round(float64(srcH) * float64(width) / float64(srcW)))
		if h < 1 {
			h = 1
		}
		return width, h
	}
	if width == 0 && height > 0 {
		w := int(math.Round(float64(srcW) * float64(height) / float64(srcH)))
		if w < 1 {
			w = 1
		}
		return w, height
	}
	scale := math.Min(float64(width)/float64(srcW), float64(height)/float64(srcH))
	w := int(math.Round(float64(srcW) * scale))
	h := int(math.Round(float64(srcH) * scale))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

// Transform decodes data, applies resize/format options, and encodes the
// result. A request that does not change anything returns the original bytes
// with Changed=false.
func Transform(data []byte, contentType string, opts Options) (Result, error) {
	srcFormat := sourceFormat(contentType)
	if srcFormat == "" {
		return Result{}, errors.New("unsupported source image type")
	}
	format := opts.Format
	if format == "" {
		format = srcFormat
	}
	if opts.Width == 0 && opts.Height == 0 && format == srcFormat {
		return Result{
			Data:        data,
			ContentType: contentType,
			Format:      srcFormat,
			Changed:     false,
		}, nil
	}

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, err
	}
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return Result{}, errors.New("empty source image")
	}
	targetW, targetH := targetSize(srcW, srcH, opts.Width, opts.Height)

	var img image.Image = src
	if targetW != srcW || targetH != srcH {
		dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
		img = dst
	}

	var out bytes.Buffer
	switch format {
	case "jpeg":
		if hasAlpha(img) {
			img = flattenOntoWhite(img)
		}
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
			return Result{}, err
		}
	case "png":
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&out, img); err != nil {
			return Result{}, err
		}
	case "webp":
		if err := webp.Encode(&out, img, webp.Options{Quality: webpQuality, Method: 4}); err != nil {
			return Result{}, err
		}
	case "avif":
		encoded, err := encodeAVIF(img)
		if err != nil {
			return Result{}, err
		}
		out.Write(encoded)
	default:
		return Result{}, errors.New("unsupported output image type")
	}
	return Result{
		Data:        out.Bytes(),
		ContentType: "image/" + format,
		Format:      format,
		Width:       targetW,
		Height:      targetH,
		Changed:     true,
	}, nil
}

// encodeAVIF prefers ffmpeg's libsvtav1 encoder when available because it is
// much faster than the pure-Go WASM fallback for large covers. Images with
// alpha use the pure-Go libavif encoder so transparency is preserved.
func encodeAVIF(img image.Image) ([]byte, error) {
	if !hasAlpha(img) {
		if data, err := encodeAVIFFFmpeg(img); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	var out bytes.Buffer
	if err := avif.Encode(&out, img, avif.Options{
		Quality:           55,
		QualityAlpha:      55,
		Speed:             10,
		ChromaSubsampling: image.YCbCrSubsampleRatio420,
	}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func encodeAVIFFFmpeg(img image.Image) ([]byte, error) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)

	tmp, err := os.CreateTemp("", "mingyu-avif-*.avif")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "rawvideo", "-pix_fmt", "rgba",
		"-s", fmt.Sprintf("%dx%d", b.Dx(), b.Dy()),
		"-i", "pipe:0",
		"-frames:v", "1",
		"-c:v", "libsvtav1", "-preset", "11", "-crf", "40",
		"-f", "avif", tmpPath,
	)
	cmd.Stdin = bytes.NewReader(rgba.Pix)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg avif: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return os.ReadFile(tmpPath)
}

func hasAlpha(img image.Image) bool {
	switch m := img.(type) {
	case *image.RGBA:
		for i := 3; i < len(m.Pix); i += 4 {
			if m.Pix[i] != 0xff {
				return true
			}
		}
		return false
	case *image.NRGBA:
		for i := 3; i < len(m.Pix); i += 4 {
			if m.Pix[i] != 0xff {
				return true
			}
		}
		return false
	case *image.Paletted:
		for _, c := range m.Palette {
			if _, _, _, a := c.RGBA(); a != 0xffff {
				return true
			}
		}
		return false
	case *image.YCbCr, *image.Gray, *image.Gray16, *image.CMYK:
		return false
	default:
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				_, _, _, a := img.At(x, y).RGBA()
				if a != 0xffff {
					return true
				}
			}
		}
		return false
	}
}

func flattenOntoWhite(img image.Image) image.Image {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}

// Middleware wraps an http.Handler and applies query-driven image transforms
// to successful raster image responses. Non-image responses, error responses
// and requests without transform parameters pass through unchanged.
func Middleware(next http.Handler) http.Handler {
	return MiddlewareWithCache(next, "")
}

// MiddlewareWithCache is Middleware with a persistent on-disk variant cache
// using DefaultCacheMaxBytes.
func MiddlewareWithCache(next http.Handler, cacheDir string) http.Handler {
	return MiddlewareWithCacheLimit(next, cacheDir, DefaultCacheMaxBytes)
}

// MiddlewareWithCacheLimit is Middleware with a persistent on-disk variant
// cache capped at maxBytes. Transformed outputs are keyed by source bytes and
// normalized options, so a changed source image or different size/format
// produces a new entry while repeat requests are served without decoding or
// re-encoding. A non-positive maxBytes disables the cache.
func MiddlewareWithCacheLimit(next http.Handler, cacheDir string, maxBytes int64) http.Handler {
	cacheEnabled := cacheDir != "" && maxBytes > 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		acceptHeader := strings.Join(r.Header.Values("Accept"), ",")
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
			(!HasTransformQuery(q) && !AcceptWantsNegotiation(acceptHeader)) {
			next.ServeHTTP(w, r)
			return
		}

		originalMethod := r.Method
		// Always fetch the full source representation with GET, without Range
		// or conditional headers, so the result can be decoded and re-encoded.
		// Conditional/Range semantics for the transformed response are handled
		// below after the output is produced.
		req := r.Clone(r.Context())
		req.Method = http.MethodGet
		req.Header = r.Header.Clone()
		req.Header.Del("Range")
		req.Header.Del("If-Range")
		req.Header.Del("If-None-Match")
		req.Header.Del("If-Modified-Since")

		cw := newCaptureWriter()
		next.ServeHTTP(cw, req)

		contentType := cw.Header().Get("Content-Type")
		if cw.status != http.StatusOK || !isTransformableImage(contentType) {
			cw.copyTo(w, originalMethod == http.MethodHead)
			return
		}

		opts, err := ParseOptions(q)
		if err != nil {
			writeInvalidQuery(w, originalMethod == http.MethodHead, err.Error())
			return
		}
		explicitFormat := opts.Format != ""
		srcFormat := sourceFormat(contentType)
		if !explicitFormat {
			if chosen := negotiateAcceptFormat(acceptHeader, srcFormat); chosen != "" {
				opts.Format = chosen
			}
		}
		varyAccept := !explicitFormat
		pass := func() {
			if varyAccept {
				appendVary(cw.Header(), "Accept")
			}
			cw.copyTo(w, originalMethod == http.MethodHead)
		}
		if opts.IsZero() {
			pass()
			return
		}

		targetFormat := opts.Format
		if targetFormat == "" {
			targetFormat = srcFormat
		}
		body := cw.body.Bytes()
		key := variantKey(body, srcFormat, opts)
		ext := formatExtension(targetFormat)
		var result Result
		cached := false
		if cacheEnabled {
			if data, ok := cacheGet(cacheDir, key, ext); ok {
				result = Result{
					Data:        data,
					ContentType: "image/" + targetFormat,
					Format:      targetFormat,
					Changed:     true,
				}
				cached = true
			}
		}
		if !cached {
			var err error
			result, err = Transform(body, contentType, opts)
			if err != nil {
				// Corrupt/unsupported source: keep the original image rather
				// than breaking covers or avatars that were displayable before.
				pass()
				return
			}
			if !result.Changed {
				pass()
				return
			}
			if cacheEnabled {
				cachePut(cacheDir, key, formatExtension(result.Format), result.Data, maxBytes)
			}
		}

		header := w.Header()
		copyHeader(header, cw.Header())
		for _, key := range []string{
			"Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified",
		} {
			header.Del(key)
		}
		if varyAccept {
			appendVary(header, "Accept")
		}
		header.Set("Content-Type", result.ContentType)
		header.Set("Accept-Ranges", "bytes")
		header.Set("ETag", bytesETag(result.Data))

		modTime := time.Time{}
		if lm := cw.Header().Get("Last-Modified"); lm != "" {
			if parsed, err := http.ParseTime(lm); err == nil {
				modTime = parsed
				header.Set("Last-Modified", lm)
			}
		}
		http.ServeContent(w, r, "image."+formatExtension(result.Format), modTime, bytes.NewReader(result.Data))
	})
}

func formatExtension(format string) string {
	switch format {
	case "jpeg":
		return "jpg"
	case "png":
		return "png"
	case "webp":
		return "webp"
	case "avif":
		return "avif"
	default:
		return "img"
	}
}

func bytesETag(data []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte("mingyu-image-variant:"))
	_, _ = h.Write(data)
	return `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}

func copyHeader(dst, src http.Header) {
	for key, vals := range src {
		for _, v := range vals {
			dst.Add(key, v)
		}
	}
}

func writeInvalidQuery(w http.ResponseWriter, headOnly bool, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusBadRequest)
	if headOnly {
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"code":    "validation_failed",
			"message": "Invalid image query: " + message,
		},
	})
}

type captureWriter struct {
	header  http.Header
	status  int
	written bool
	body    bytes.Buffer
}

func newCaptureWriter() *captureWriter {
	return &captureWriter{header: make(http.Header), status: http.StatusOK}
}

func (c *captureWriter) Header() http.Header { return c.header }

func (c *captureWriter) WriteHeader(status int) {
	if c.written {
		return
	}
	c.status = status
	c.written = true
}

func (c *captureWriter) Write(p []byte) (int, error) {
	if !c.written {
		c.WriteHeader(http.StatusOK)
	}
	return c.body.Write(p)
}

// copyTo writes the captured downstream response to w. For HEAD requests the
// headers (including Content-Length) are preserved but no body is sent.
func (c *captureWriter) copyTo(w http.ResponseWriter, headOnly bool) {
	header := w.Header()
	copyHeader(header, c.header)
	w.WriteHeader(c.status)
	if headOnly {
		return
	}
	_, _ = io.Copy(w, &c.body)
}
