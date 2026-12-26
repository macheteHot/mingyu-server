package apiv1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	signedMediaDefaultTTL = time.Hour
	signedMediaMinTTL     = 60 * time.Second
	signedMediaMaxTTL     = 24 * time.Hour
)

// mediaSig computes the HMAC-SHA256 signature for a signed media URL. The
// canonical payload is kind, user id and expiry plus every non-auth query
// parameter sorted by url.Values.Encode().
func (s *Server) mediaSig(kind, userID string, exp int64, params url.Values) string {
	filtered := url.Values{}
	for key, vals := range params {
		switch strings.ToLower(key) {
		case "uid", "exp", "sig":
			continue
		}
		filtered[key] = append([]string(nil), vals...)
	}
	payload := strings.ToLower(strings.TrimSpace(kind)) + "\n" +
		userID + "\n" +
		strconv.FormatInt(exp, 10) + "\n" +
		filtered.Encode()
	mac := hmac.New(sha256.New, s.mediaSecret)
	_, _ = mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) mediaBaseURL(r *http.Request) string {
	if base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/"); base != "" {
		return base
	}
	scheme := "http"
	if r != nil {
		if r.TLS != nil {
			scheme = "https"
		} else if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
			first, _, _ := strings.Cut(proto, ",")
			if strings.EqualFold(strings.TrimSpace(first), "https") {
				scheme = "https"
			}
		}
	}
	host := "localhost"
	if r != nil && strings.TrimSpace(r.Host) != "" {
		host = r.Host
	}
	return scheme + "://" + host
}

// SignedMediaURL mints an absolute signed media URL. ttl <= 0 selects the
// default one hour; other values are clamped to 60s..24h.
func (s *Server) SignedMediaURL(r *http.Request, kind, userID, path string, params url.Values, ttl time.Duration) (string, time.Time) {
	if ttl <= 0 {
		if configured := s.cfg.API.SignedMediaTTLSeconds; configured > 0 {
			ttl = time.Duration(configured) * time.Second
		} else {
			ttl = signedMediaDefaultTTL
		}
	}
	if ttl < signedMediaMinTTL {
		ttl = signedMediaMinTTL
	}
	if ttl > signedMediaMaxTTL {
		ttl = signedMediaMaxTTL
	}
	exp := time.Now().Add(ttl).Unix()
	expiresAt := time.Unix(exp, 0).UTC()

	pathOnly := path
	rawQuery := ""
	if i := strings.IndexByte(pathOnly, '?'); i >= 0 {
		rawQuery = pathOnly[i+1:]
		pathOnly = pathOnly[:i]
	}
	if !strings.HasPrefix(pathOnly, "/") {
		pathOnly = "/" + pathOnly
	}

	q := url.Values{}
	if rawQuery != "" {
		if existing, err := url.ParseQuery(rawQuery); err == nil {
			for key, vals := range existing {
				for _, v := range vals {
					q.Add(key, v)
				}
			}
		}
	}
	for key, vals := range params {
		for _, v := range vals {
			q.Add(key, v)
		}
	}
	// Auth parameters are always generated here, never accepted from callers.
	for _, key := range []string{"uid", "exp", "sig"} {
		q.Del(key)
	}
	q.Set("uid", userID)
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", s.mediaSig(kind, userID, exp, q))

	u := s.mediaBaseURL(r) + pathOnly + "?" + q.Encode()
	return u, expiresAt
}

// VerifySignedMedia validates uid/exp/sig query parameters against kind and
// returns the signed-in user. It returns false for missing, tampered, expired
// or unknown-user signatures.
func (s *Server) VerifySignedMedia(r *http.Request, kind string) (*store.User, bool) {
	q := r.URL.Query()
	uid := strings.TrimSpace(q.Get("uid"))
	expStr := strings.TrimSpace(q.Get("exp"))
	sig := strings.TrimSpace(q.Get("sig"))
	if uid == "" || expStr == "" || sig == "" || s.store == nil {
		return nil, false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return nil, false
	}
	expected := s.mediaSig(kind, uid, exp, q)
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return nil, false
	}
	user, err := s.store.UserByID(r.Context(), uid)
	if err != nil {
		return nil, false
	}
	return user, true
}

// requireMediaUser authenticates a media request using either a signed URL
// query or the normal API authentication rules, writing the v1 error body on
// failure.
func (s *Server) requireMediaUser(w http.ResponseWriter, r *http.Request, kind string) (*store.User, bool) {
	q := r.URL.Query()
	if q.Get("uid") != "" || q.Get("exp") != "" || q.Get("sig") != "" {
		if user, ok := s.VerifySignedMedia(r, kind); ok {
			return user, true
		}
		writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Invalid or expired signed media URL", nil)
		return nil, false
	}
	return s.requireUser(w, r)
}
