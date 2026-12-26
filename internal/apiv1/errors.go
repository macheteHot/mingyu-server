package apiv1

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Stable machine-readable error codes from docs/api-v1.md.
const (
	CodeBadRequest          = "bad_request"
	CodeInvalidToken        = "invalid_token"
	CodeForbidden           = "forbidden"
	CodeCrossSiteRequest    = "cross_site_request"
	CodeNotFound            = "not_found"
	CodeConflict            = "conflict"
	CodePreconditionFailed  = "precondition_failed"
	CodeRangeNotSatisfiable = "range_not_satisfiable"
	CodeValidationFailed    = "validation_failed"
	CodeRateLimited         = "rate_limited"
	CodeInternalError       = "internal_error"
	CodeServiceUnavailable  = "service_unavailable"
)

const maxJSONBodyBytes = 1 << 20

// ErrorResponse is the v1 error envelope. It is exported so generated API docs
// can reflect the Go type.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody is the stable machine-readable error payload.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details"`
}

// writeJSON writes a JSON response with the v1 content type.
func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		body, _ = json.Marshal(ErrorResponse{Error: ErrorBody{
			Code:    CodeInternalError,
			Message: localizeErrorMessage(errorLanguageOf(w), "Failed to encode response"),
		}})
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status == http.StatusNoContent || len(body) == 0 {
		return
	}
	_, _ = w.Write(body)
}

// writeError writes the v1 error body. details is always present (null when
// unused).
func writeError(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, ErrorResponse{Error: ErrorBody{
		Code:    code,
		Message: localizeErrorMessage(errorLanguageOf(w), message),
		Details: details,
	}})
}

// decodeJSON decodes a single JSON request body up to 1 MiB. Explicit
// non-JSON Content-Types are rejected; an absent Content-Type is tolerated so
// simple clients still work. Unknown fields are ignored for forward
// compatibility.
func decodeJSON(r *http.Request, dst any) error {
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != "application/json" && !strings.HasSuffix(strings.ToLower(mt), "+json")) {
			return errors.New("request body must be JSON")
		}
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		return errors.New("cannot read request body")
	}
	if len(data) > maxJSONBodyBytes {
		return errors.New("request body too large")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty JSON body")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON body")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("invalid JSON body")
	}
	return nil
}

// pagination parses offset and limit query parameters. Negative/invalid
// offsets become 0; invalid or missing limits use defaultLimit; limits are
// capped at maxLimit when maxLimit > 0.
func pagination(r *http.Request, defaultLimit, maxLimit int) (offset, limit int) {
	if defaultLimit <= 0 {
		defaultLimit = 50
	}
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			offset = n
		}
	}
	limit = defaultLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if maxLimit > 0 && limit > maxLimit {
		limit = maxLimit
	}
	return offset, limit
}

// isoNow returns the current UTC time as an ISO 8601 string.
func isoNow() string { return formatISO(time.Now()) }

// formatISO formats t in UTC as an ISO 8601/RFC3339 timestamp.
func formatISO(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// formatUnixMillisOrEmpty converts Unix milliseconds to a nullable JSON
// number. Non-positive values (no value) return nil.
func formatUnixMillisOrEmpty(ms int64) *int64 {
	if ms <= 0 {
		return nil
	}
	v := ms
	return &v
}
