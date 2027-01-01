package apiv1

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/media"
)

// ifNoneMatchHeader performs weak comparison of an If-None-Match header value
// against etag. It supports "*" and comma-separated tag lists.
func ifNoneMatchHeader(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	want := normalizeETag(etag)
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == "*" {
			return true
		}
		if normalizeETag(candidate) == want {
			return true
		}
	}
	return false
}

func normalizeETag(tag string) string {
	tag = strings.TrimSpace(tag)
	tag = strings.TrimPrefix(tag, "W/")
	return strings.TrimSpace(tag)
}

// requestIfNoneMatch reports whether any If-None-Match header on the request
// matches etag.
func requestIfNoneMatch(r *http.Request, etag string) bool {
	for _, raw := range r.Header.Values("If-None-Match") {
		if ifNoneMatchHeader(raw, etag) {
			return true
		}
	}
	return false
}

// conditionalETag hashes the marshaled response body together with the caller,
// request path and normalized query so changes to either the payload or the
// request scope produce a different validator.
func conditionalETag(namespace, userID string, r *http.Request, body []byte) string {
	scope := namespace + "|" + userID + "|" + r.URL.Path + "|" + r.URL.Query().Encode()
	return media.BytesETag(scope, body)
}

// writeConditionalJSON writes a private, ETag-validated JSON response. Matching
// If-None-Match requests get an empty 304 response that still carries the
// current ETag and cache headers.
func writeConditionalJSON(w http.ResponseWriter, r *http.Request, status int, v any, namespace, userID string) {
	body, err := json.Marshal(v)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: ErrorBody{
			Code:    CodeInternalError,
			Message: "Failed to encode response",
		}})
		return
	}
	etag := conditionalETag(namespace, userID, r, body)
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "private, no-cache")
	h.Set("Vary", "Authorization")
	if requestIfNoneMatch(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status == http.StatusNoContent || len(body) == 0 {
		return
	}
	_, _ = w.Write(body)
}
