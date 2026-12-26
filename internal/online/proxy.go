package online

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
)

const userAgent = "MingyuServer/1.0"

// Serve plays a source track. With auto-download on, the library copy is
// queued in the background, but the first play streams directly from the source
// so the listener does not wait for the download to finish (or for an m4a's
// trailing moov atom to land). Once the download is complete, later plays
// serve the local file.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, prefix, id string) error {
	if s.cfg.AutoDownload {
		if job := s.EnsureDownload(prefix, id); job != nil {
			select {
			case <-job.done:
				if _, err := job.result(); err == nil {
					return s.serveFinished(w, r, job)
				}
			default:
				s.log.Debug("streaming source track directly while download continues",
					"source", prefix, "id", id)
			}
		}
	}
	return s.serveProxy(w, r, prefix, id)
}

// serveFinished serves the already-downloaded file with full Range support.
func (s *Service) serveFinished(w http.ResponseWriter, r *http.Request, job *downloadJob) error {
	path, err := job.result()
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	_ = media.ServeFile(w, r, f, filepath.Base(path), media.ContentType(path))
	return nil
}

// serveProxy proxies the resolved audio. Some upstreams throttle a plain GET
// but serve an open-ended Range at full speed, so always send one and translate
// the 206 back to 200 when the client did not ask for a range.
func (s *Service) serveProxy(w http.ResponseWriter, r *http.Request, prefix, id string) error {
	started := time.Now()

	clientRange := strings.TrimSpace(r.Header.Get("Range"))
	forced := clientRange == ""
	upstreamRange := clientRange
	if forced {
		upstreamRange = "bytes=0-"
	}

	resp, err := s.fetch(r, prefix, id, upstreamRange, false)
	if resp != nil && resp.StatusCode >= 400 && resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		// The signed URL was accepted at resolve time and rejected later. Forget
		// it and ask for a fresh signature once.
		resp.Body.Close()
		resp = nil
		s.dropResolve(prefix, id)
		resp, err = s.fetch(r, prefix, id, upstreamRange, true)
	}
	if resp != nil && resp.StatusCode >= 400 && resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		resp.Body.Close()
		resp = nil
	}
	if resp == nil {
		// Still refused: let the source stream the bytes itself for a plain GET.
		// That cannot seek, so an explicit Range request gets 503 instead of a
		// misleading 200 without a length.
		if err != nil {
			s.log.Warn("source proxy failed, falling back to stream", "source", prefix, "id", id, "err", err)
		} else {
			s.log.Warn("source proxy rejected, falling back to stream", "source", prefix, "id", id)
		}
		if clientRange != "" {
			w.Header().Set("Accept-Ranges", "none")
			http.Error(w, "preview does not support byte ranges yet", http.StatusServiceUnavailable)
			return nil
		}
		return s.pipe(w, r, prefix, id)
	}
	defer resp.Body.Close()

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || strings.HasPrefix(strings.ToLower(contentType), "application/octet-stream") {
		// Some upstreams serve m4a as octet-stream; browsers refuse that MIME type.
		contentType = "audio/mp4"
	}
	for _, h := range []string{"ETag", "Last-Modified"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Content-Type", contentType)

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		w.Header().Set("Accept-Ranges", "bytes")
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			w.Header().Set("Content-Range", cr)
		}
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return nil
	}

	if forced {
		total := totalFromContentRange(resp.Header.Get("Content-Range"))
		if total <= 0 {
			if n, err := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("Content-Length")), 10, 64); err == nil {
				total = n
			}
		}
		if total > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
			w.Header().Set("Accept-Ranges", "bytes")
		} else {
			// No known length: say so explicitly so clients do not expect seek.
			w.Header().Set("Accept-Ranges", "none")
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return nil
		}
		n, copyErr := io.CopyBuffer(w, resp.Body, make([]byte, 64*1024))
		s.log.Debug("source stream", "source", prefix, "id", id, "status", resp.StatusCode,
			"clientRange", clientRange, "bytes", n, "elapsed", time.Since(started).Round(time.Millisecond), "err", copyErr)
		return nil
	}

	if resp.StatusCode == http.StatusPartialContent {
		w.Header().Set("Accept-Ranges", "bytes")
		for _, h := range []string{"Content-Length", "Content-Range"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.WriteHeader(http.StatusPartialContent)
		if r.Method == http.MethodHead {
			return nil
		}
		n, copyErr := io.CopyBuffer(w, resp.Body, make([]byte, 64*1024))
		s.log.Debug("source stream", "source", prefix, "id", id, "status", resp.StatusCode,
			"clientRange", clientRange, "bytes", n, "elapsed", time.Since(started).Round(time.Millisecond), "err", copyErr)
		return nil
	}

	// The upstream ignored Range and returned the whole body. Serve the
	// requested slice ourselves so the client still gets a standard 206/416.
	if resp.StatusCode == http.StatusOK {
		total, _ := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("Content-Length")), 10, 64)
		if total <= 0 {
			w.Header().Set("Accept-Ranges", "none")
			http.Error(w, "preview stream has unknown length", http.StatusServiceUnavailable)
			return nil
		}
		return serveSlicedRange(w, r, resp.Body, total)
	}

	for _, h := range []string{"Content-Length", "Content-Range"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return nil
	}
	n, copyErr := io.CopyBuffer(w, resp.Body, make([]byte, 64*1024))
	s.log.Debug("source stream", "source", prefix, "id", id, "status", resp.StatusCode,
		"clientRange", clientRange, "bytes", n, "elapsed", time.Since(started).Round(time.Millisecond), "err", copyErr)
	return nil
}

func totalFromContentRange(value string) int64 {
	i := strings.LastIndex(value, "/")
	if i < 0 {
		return 0
	}
	total := strings.TrimSpace(value[i+1:])
	if total == "" || total == "*" {
		return 0
	}
	n, err := strconv.ParseInt(total, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// serveSlicedRange answers a single Range request from a full upstream body.
func serveSlicedRange(w http.ResponseWriter, r *http.Request, body io.Reader, total int64) error {
	start, end, ok := parseSingleRange(r.Header.Get("Range"), total)
	if !ok {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return nil
	}
	length := end - start + 1
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(http.StatusPartialContent)
	if r.Method == http.MethodHead {
		return nil
	}
	if start > 0 {
		if _, err := io.CopyN(io.Discard, body, start); err != nil {
			return nil
		}
	}
	_, _ = io.CopyN(w, body, length)
	return nil
}

func parseSingleRange(header string, total int64) (start, end int64, ok bool) {
	h := strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(h), "bytes=") || total <= 0 {
		return 0, 0, false
	}
	spec := strings.TrimSpace(h[len("bytes="):])
	if i := strings.Index(spec, ","); i >= 0 {
		spec = spec[:i]
	}
	startStr, endStr, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false
	}
	startStr, endStr = strings.TrimSpace(startStr), strings.TrimSpace(endStr)
	if startStr == "" {
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		if n > total {
			n = total
		}
		return total - n, total - 1, true
	}
	first, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || first < 0 || first >= total {
		return 0, 0, false
	}
	if endStr == "" {
		return first, total - 1, true
	}
	last, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || last < first {
		return 0, 0, false
	}
	if last >= total {
		last = total - 1
	}
	return first, last, true
}

// fetch resolves (optionally bypassing the cache) and performs one source
// request.
func (s *Service) fetch(r *http.Request, prefix, id, upstreamRange string, fresh bool) (*http.Response, error) {
	info, err := s.resolveInfo(r.Context(), prefix, id, fresh)
	if err != nil {
		return nil, err
	}
	url := info.url
	method := http.MethodGet
	if r.Method == http.MethodHead {
		method = http.MethodHead
	}
	req, err := http.NewRequestWithContext(r.Context(), method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", upstreamRange)
	req.Header.Set("User-Agent", userAgent)
	for k, v := range info.headers {
		req.Header.Set(k, v)
	}
	sourceName := ""
	if src := s.sourceByPrefix(prefix); src != nil {
		sourceName = src.Def().Name
		for k, v := range src.RequestHeaders() {
			req.Header.Set(k, v)
		}
	}
	return s.httpClientForSource(r.Context(), sourceName, 0).Do(req)
}

// pipe streams the audio through the source's own downloader. Headers are
// already committed when this runs, so errors are logged rather than returned.
func (s *Service) pipe(w http.ResponseWriter, r *http.Request, prefix, id string) error {
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return fmt.Errorf("unknown source")
	}

	w.Header().Set("Content-Type", "audio/mp4")
	w.Header().Set("Accept-Ranges", "none")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return nil
	}

	started := time.Now()
	if err := src.Pipe(r.Context(), w, id); err != nil {
		s.log.Warn("stream pipe failed", "source", prefix, "id", id, "err", err)
	} else {
		s.log.Debug("source pipe", "source", prefix, "id", id,
			"elapsed", time.Since(started).Round(time.Millisecond))
	}
	return nil
}
