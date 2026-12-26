package apiv1

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

func TestCoreServerInfo(t *testing.T) {
	env := newTestEnv(t)
	env.srv.cfg.BaseURL = "https://music.example.com/"
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("server info status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var info ServerInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Name != ServerName || info.Version != ServerVersion || info.API.Version != "v1" {
		t.Fatalf("info = %+v", info)
	}
	if info.Capabilities.Online || info.Capabilities.AI || info.Capabilities.AudioRecognition ||
		info.Capabilities.HighPrecisionLyrics || !info.Capabilities.Transcoding ||
		!info.Capabilities.ShareResolve || !info.Capabilities.SignedMediaURLs {
		t.Fatalf("capabilities = %+v", info.Capabilities)
	}
	wantMethods := []string{"bearer", "apiKey", "webSession"}
	if len(info.Auth.Methods) != len(wantMethods) {
		t.Fatalf("auth methods = %v", info.Auth.Methods)
	}
	for i, want := range wantMethods {
		if info.Auth.Methods[i] != want {
			t.Fatalf("auth methods = %v", info.Auth.Methods)
		}
	}
	if info.Auth.LoginURL != "https://music.example.com/" {
		t.Fatalf("auth info = %+v", info.Auth)
	}
	if err := env.store.SetSettings(t.Context(), map[string]string{
		"lyric.gen.enabled": "1",
		"lyric.gen.baseurl": "https://model.example/v1",
		"lyric.gen.model":   "audio-model",
		"lyric.gen.apikey":  "sk-test",
	}); err != nil {
		t.Fatal(err)
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("configured server info status = %d body=%s", rec.Code, rec.Body.String())
	}
	info = ServerInfo{}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.Capabilities.AudioRecognition || !info.Capabilities.HighPrecisionLyrics {
		t.Fatalf("configured capabilities = %+v", info.Capabilities)
	}
}

func TestCoreRouteRegistry(t *testing.T) {
	routes := AllRoutes()
	if len(routes) < 5 {
		t.Fatalf("route table has %d routes", len(routes))
	}
	found := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Method == "" || spec.Pattern == "" || spec.Handler == nil ||
			spec.Summary == "" || spec.Tag == "" {
			t.Fatalf("incomplete route spec: %+v", spec)
		}
		if !strings.HasPrefix(spec.Pattern, "/") {
			t.Fatalf("route pattern must be path-only: %q", spec.Pattern)
		}
		switch spec.Auth {
		case AuthPublic, AuthUser, AuthUserOrSigned:
		default:
			t.Fatalf("route %s %s has invalid auth mode %q", spec.Method, spec.Pattern, spec.Auth)
		}
		key := spec.Method + " " + spec.Pattern
		if _, dup := found[key]; dup {
			t.Fatalf("duplicate route %s", key)
		}
		found[key] = spec
	}
	for _, key := range []string{
		"GET /api/v1/server/info",
		"POST /api/v1/auth/revoke",
		"GET /api/v1/me",
		"GET /api/v1/me/avatar",
	} {
		if _, ok := found[key]; !ok {
			t.Fatalf("missing core route %s", key)
		}
	}
	info := found["GET /api/v1/server/info"]
	if info.Auth != AuthPublic || info.RequestType != nil || len(info.ResponseTypes) == 0 ||
		info.ResponseTypes[0].Status != http.StatusOK || info.ResponseTypes[0].Type == nil {
		t.Fatalf("server info route metadata = %+v", info)
	}
	if found["GET /api/v1/me/avatar"].Auth != AuthUserOrSigned {
		t.Fatalf("avatar route auth = %q", found["GET /api/v1/me/avatar"].Auth)
	}
	if got := Routes(); len(got) != len(routes) {
		t.Fatalf("Routes() length = %d want %d", len(got), len(routes))
	}
	if pattern := routeMuxPattern(found["GET /api/v1/me"]); pattern != "GET /api/v1/me" {
		t.Fatalf("mux pattern = %q", pattern)
	}

	env := newTestEnv(t)
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("Handler() did not serve registered route: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCoreUnauthenticatedAndNotFound(t *testing.T) {
	env := newTestEnv(t)

	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("unauth content-type = %q", ct)
	}
	body := env.decodeError(t, rec)
	if body.Code != CodeInvalidToken || body.Message == "" || body.Details != nil {
		t.Fatalf("unauth error = %+v", body)
	}

	for _, h := range []http.Header{
		{"Authorization": {"Bearer definitely-wrong"}},
		{"Authorization": {"Token xyz"}},
		{"X-API-Key": {"definitely-wrong"}},
	} {
		rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, h)
		if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
			t.Fatalf("bad auth %v = %d %s", h, rec.Code, rec.Body.String())
		}
	}

	rec = env.request(t, http.MethodGet, "/api/v1/no-such-endpoint", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("not found = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCoreMeAndTokenSources(t *testing.T) {
	env := newTestEnv(t)

	loadMe := func(rec *httptest.ResponseRecorder) UserProfile {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("me status = %d body=%s", rec.Code, rec.Body.String())
		}
		var p UserProfile
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	profile := loadMe(env.request(t, http.MethodGet, "/api/v1/me", nil, nil))
	if profile.ID != env.user.ID || profile.Username != "alice" || !profile.Admin ||
		profile.HasAvatar || profile.AvatarVersion != nil {
		t.Fatalf("profile = %+v", profile)
	}
	// X-API-Key is accepted as an alternative to Bearer.
	profile = loadMe(env.request(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"X-API-Key": {env.token}}))
	if profile.ID != env.user.ID {
		t.Fatalf("api-key profile = %+v", profile)
	}

	path := libraryfs.AvatarPath(env.srv.avatarsDir, env.user.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("\xff\xd8\xff\xe0avatar\xff\xd9"), 0o644); err != nil {
		t.Fatal(err)
	}
	profile = loadMe(env.request(t, http.MethodGet, "/api/v1/me", nil, nil))
	if !profile.HasAvatar || profile.AvatarVersion == nil || *profile.AvatarVersion <= 0 {
		t.Fatalf("profile with avatar = %+v", profile)
	}
}

func TestCoreCookieSessionAuthAndCrossSite(t *testing.T) {
	env := newTestEnv(t)
	signCookie := func(secret, username string, exp int64) string {
		payload := fmt.Sprintf("%s|%d", username, exp)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(payload))
		return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
			base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	}
	cookie := func(secret string, exp int64) string {
		return "oms_session=" + signCookie(secret, env.user.Username, exp)
	}

	cases := []struct {
		name    string
		headers http.Header
		status  int
		code    string
	}{
		{"cookie", http.Header{"Cookie": {cookie(env.cfg.SessionSecret, time.Now().Add(time.Hour).Unix())}}, http.StatusOK, ""},
		{"same origin", http.Header{
			"Cookie": {cookie(env.cfg.SessionSecret, time.Now().Add(time.Hour).Unix())},
			"Origin": {"http://example.com"},
		}, http.StatusOK, ""},
		{"same fetch site", http.Header{
			"Cookie":         {cookie(env.cfg.SessionSecret, time.Now().Add(time.Hour).Unix())},
			"Sec-Fetch-Site": {"same-origin"},
		}, http.StatusOK, ""},
		{"cross origin", http.Header{
			"Cookie": {cookie(env.cfg.SessionSecret, time.Now().Add(time.Hour).Unix())},
			"Origin": {"https://evil.example"},
		}, http.StatusForbidden, CodeCrossSiteRequest},
		{"cross fetch site", http.Header{
			"Cookie":         {cookie(env.cfg.SessionSecret, time.Now().Add(time.Hour).Unix())},
			"Sec-Fetch-Site": {"cross-site"},
		}, http.StatusForbidden, CodeCrossSiteRequest},
		{"expired", http.Header{"Cookie": {cookie(env.cfg.SessionSecret, time.Now().Add(-time.Minute).Unix())}}, http.StatusUnauthorized, CodeInvalidToken},
		{"wrong secret", http.Header{"Cookie": {cookie("wrong-secret", time.Now().Add(time.Hour).Unix())}}, http.StatusUnauthorized, CodeInvalidToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(t, http.MethodGet, "/api/v1/me", nil, tc.headers)
			if rec.Code != tc.status {
				t.Fatalf("status = %d want %d body=%s", rec.Code, tc.status, rec.Body.String())
			}
			if tc.code != "" {
				if got := env.decodeError(t, rec).Code; got != tc.code {
					t.Fatalf("error code = %q want %q", got, tc.code)
				}
			}
		})
	}

	// Bearer auth is not a browser cookie flow, so cross-site headers do not
	// block native/client requests.
	rec := env.request(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"Origin": {"https://evil.example"}, "Sec-Fetch-Site": {"cross-site"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer + cross-site = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCoreAuthRevoke(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	rec := env.request(t, http.MethodPost, "/api/v1/auth/revoke", nil, nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("revoke = %d %q", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me", nil, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("me after revoke = %d %s", rec.Code, rec.Body.String())
	}
	// Revoking an already revoked token is 401.
	rec = env.request(t, http.MethodPost, "/api/v1/auth/revoke", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("second revoke = %d %s", rec.Code, rec.Body.String())
	}

	// Revoke via X-API-Key.
	plain, id, err := env.auth.CreateToken(ctx, env.user.ID, "second")
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("empty token id")
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/revoke", nil,
		http.Header{"X-API-Key": {plain}})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("api-key revoke = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"X-API-Key": {plain}})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("me with revoked api-key = %d %s", rec.Code, rec.Body.String())
	}

	// Cookie session auth has no server-side token to revoke.
	payload := fmt.Sprintf("%s|%d", env.user.Username, time.Now().Add(time.Hour).Unix())
	mac := hmac.New(sha256.New, []byte(env.cfg.SessionSecret))
	_, _ = mac.Write([]byte(payload))
	cookie := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/revoke", nil,
		http.Header{"Cookie": {"oms_session=" + cookie}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("cookie revoke = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCoreSignedMediaURLs(t *testing.T) {
	env := newTestEnv(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/songs/so-1/stream", nil)
	rawURL, expiresAt := env.srv.SignedMediaURL(req, "stream", env.user.ID,
		"/api/v1/songs/so-1/stream", url.Values{"quality": {"320"}}, 0)
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "http" || parsed.Host != "example.com" || parsed.Path != "/api/v1/songs/so-1/stream" {
		t.Fatalf("signed URL = %s", rawURL)
	}
	q := parsed.Query()
	if q.Get("quality") != "320" || q.Get("uid") != env.user.ID ||
		q.Get("exp") == "" || q.Get("sig") == "" {
		t.Fatalf("signed query = %v", q)
	}
	for _, forbidden := range []string{"token", "apiKey", "authorization"} {
		if q.Get(forbidden) != "" {
			t.Fatalf("signed URL leaked %s: %s", forbidden, rawURL)
		}
	}
	now := time.Now()
	if d := expiresAt.Sub(now); d < 59*time.Minute || d > 61*time.Minute {
		t.Fatalf("default expiry delta = %v", d)
	}
	if exp, _ := strconv.ParseInt(q.Get("exp"), 10, 64); exp != expiresAt.Unix() {
		t.Fatalf("exp = %d expiresAt = %d", exp, expiresAt.Unix())
	}

	verify := func(raw string, kind string) (*string, bool) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, raw, nil)
		u, ok := env.srv.VerifySignedMedia(r, kind)
		if !ok {
			return nil, false
		}
		return &u.ID, true
	}
	if id, ok := verify(parsed.RequestURI(), "stream"); !ok || *id != env.user.ID {
		t.Fatalf("valid signed verify = %v %v", id, ok)
	}
	if _, ok := verify(parsed.RequestURI(), "download"); ok {
		t.Fatal("signature verified for a different endpoint kind")
	}

	// Tampering with resource params invalidates the signature.
	tampered := *parsed
	tq := tampered.Query()
	tq.Set("quality", "256")
	tampered.RawQuery = tq.Encode()
	if _, ok := verify(tampered.RequestURI(), "stream"); ok {
		t.Fatal("tampered signed URL verified")
	}
	// Tampering with expiry invalidates the signature.
	origExp, _ := strconv.ParseInt(parsed.Query().Get("exp"), 10, 64)
	tampered = *parsed
	tq = tampered.Query()
	tq.Set("exp", strconv.FormatInt(origExp+12345, 10))
	tampered.RawQuery = tq.Encode()
	if _, ok := verify(tampered.RequestURI(), "stream"); ok {
		t.Fatal("expiry-tampered signed URL verified")
	}
	// A properly signed but expired URL is rejected.
	past := time.Now().Add(-time.Minute).Unix()
	eq := parsed.Query()
	eq.Set("exp", strconv.FormatInt(past, 10))
	eq.Set("sig", env.srv.mediaSig("stream", env.user.ID, past, eq))
	expired := *parsed
	expired.RawQuery = eq.Encode()
	if _, ok := verify(expired.RequestURI(), "stream"); ok {
		t.Fatal("expired signed URL verified")
	}
	// Unknown user is rejected.
	unknownURL, _ := env.srv.SignedMediaURL(req, "stream", "usr-missing",
		"/api/v1/songs/so-1/stream", nil, time.Minute)
	if _, ok := verify(unknownURL, "stream"); ok {
		t.Fatal("unknown-user signed URL verified")
	}

	// TTL clamping and explicit BaseURL.
	if _, exp := env.srv.SignedMediaURL(req, "stream", env.user.ID, "/api/v1/x", nil, time.Second); time.Until(exp) < 55*time.Second || time.Until(exp) > 65*time.Second {
		t.Fatalf("min TTL not clamped: %v", time.Until(exp))
	}
	if _, exp := env.srv.SignedMediaURL(req, "stream", env.user.ID, "/api/v1/x", nil, 48*time.Hour); time.Until(exp) < 23*time.Hour || time.Until(exp) > 25*time.Hour {
		t.Fatalf("max TTL not clamped: %v", time.Until(exp))
	}
	env.srv.cfg.BaseURL = "https://music.example.com/"
	baseURL, _ := env.srv.SignedMediaURL(req, "cover", env.user.ID, "/api/v1/covers/al-1",
		url.Values{"size": {"600"}}, time.Minute)
	if !strings.HasPrefix(baseURL, "https://music.example.com/api/v1/covers/al-1?") {
		t.Fatalf("BaseURL signed URL = %s", baseURL)
	}
}

func TestCoreMeAvatar(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/me/avatar", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("missing avatar = %d %s", rec.Code, rec.Body.String())
	}

	img := []byte("\xff\xd8\xff\xe0avatar-jpeg-bytes\xff\xd9")
	path := libraryfs.AvatarPath(env.srv.avatarsDir, env.user.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, img, 0o644); err != nil {
		t.Fatal(err)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/me/avatar", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(img) {
		t.Fatalf("avatar = %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "image/jpeg" ||
		h.Get("Cache-Control") != "private, no-cache" ||
		h.Get("Accept-Ranges") != "bytes" ||
		h.Get("ETag") == "" || h.Get("Last-Modified") == "" ||
		h.Get("Content-Length") != strconv.Itoa(len(img)) {
		t.Fatalf("avatar headers = %v", h)
	}
	etag := h.Get("ETag")

	rec = env.request(t, http.MethodGet, "/api/v1/me/avatar", nil,
		http.Header{"If-None-Match": {etag}})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("avatar 304 = %d body=%q", rec.Code, rec.Body.String())
	}

	rec = env.request(t, http.MethodHead, "/api/v1/me/avatar", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 ||
		rec.Header().Get("Content-Length") != strconv.Itoa(len(img)) ||
		rec.Header().Get("ETag") != etag {
		t.Fatalf("avatar HEAD = %d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}

	rec = env.request(t, http.MethodGet, "/api/v1/me/avatar", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != string(img[:2]) ||
		rec.Header().Get("Content-Range") != fmt.Sprintf("bytes 0-1/%d", len(img)) ||
		rec.Header().Get("Content-Length") != "2" {
		t.Fatalf("avatar range = %d %q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me/avatar", nil,
		http.Header{"Range": {"bytes=-3"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != string(img[len(img)-3:]) {
		t.Fatalf("avatar suffix range = %d %q", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me/avatar", nil,
		http.Header{"Range": {"bytes=999-"}})
	if rec.Code != http.StatusRequestedRangeNotSatisfiable ||
		rec.Header().Get("Content-Range") != fmt.Sprintf("bytes */%d", len(img)) {
		t.Fatalf("avatar unsatisfiable range = %d headers=%v", rec.Code, rec.Header())
	}

	// Signed avatar URL works without Authorization.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/avatar", nil)
	signed, _ := env.srv.SignedMediaURL(req, "avatar", env.user.ID, "/api/v1/me/avatar", nil, time.Minute)
	parsed, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	sreq := httptest.NewRequest(http.MethodGet, parsed.RequestURI(), nil)
	srec := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(srec, sreq)
	if srec.Code != http.StatusOK || srec.Body.String() != string(img) {
		t.Fatalf("signed avatar = %d %q", srec.Code, srec.Body.String())
	}
	// Tampering with uid is rejected.
	tq := parsed.Query()
	tq.Set("uid", env.user.ID+"x")
	parsed.RawQuery = tq.Encode()
	sreq = httptest.NewRequest(http.MethodGet, parsed.RequestURI(), nil)
	srec = httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(srec, sreq)
	if srec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered signed avatar = %d %s", srec.Code, srec.Body.String())
	}
}

func TestCoreEventStoreMemory(t *testing.T) {
	es := NewMemoryEventStore()
	ctx := context.Background()
	played := time.Date(2026, 12, 22, 2, 40, 55, 0, time.UTC)
	dup, err := es.RecordPlaybackEvent(ctx, "u1", "e1", "so-1", true, played, 0)
	if err != nil || dup {
		t.Fatalf("first record = %v, %v", dup, err)
	}
	dup, err = es.RecordPlaybackEvent(ctx, "u1", "e1", "so-2", false, played.Add(time.Hour), 0)
	if err != nil || !dup {
		t.Fatalf("duplicate record = %v, %v", dup, err)
	}
	dup, err = es.RecordPlaybackEvent(ctx, "u2", "e1", "so-1", true, played, 0)
	if err != nil || dup {
		t.Fatalf("other user record = %v, %v", dup, err)
	}
	dup, err = es.RecordPlaybackEvent(ctx, "u1", "e2", "so-1", true, played, 0)
	if err != nil || dup {
		t.Fatalf("new event record = %v, %v", dup, err)
	}
}

func TestCoreHelpers(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/x?offset=5&limit=999", nil)
	offset, limit := pagination(req, 50, 200)
	if offset != 5 || limit != 200 {
		t.Fatalf("pagination clamped = %d, %d", offset, limit)
	}
	req = httptest.NewRequest(http.MethodGet, "/x?offset=-3&limit=nope", nil)
	offset, limit = pagination(req, 50, 200)
	if offset != 0 || limit != 50 {
		t.Fatalf("pagination defaults = %d, %d", offset, limit)
	}

	var dst struct {
		A string `json:"a"`
	}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":"ok","unknown":1}`))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	if err := decodeJSON(r, &dst); err != nil || dst.A != "ok" {
		t.Fatalf("decodeJSON = %+v, %v", dst, err)
	}
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":`))
	r.Header.Set("Content-Type", "application/json")
	if err := decodeJSON(r, &dst); err == nil {
		t.Fatal("decodeJSON accepted malformed JSON")
	}
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":"ok"} {}`))
	r.Header.Set("Content-Type", "application/json")
	if err := decodeJSON(r, &dst); err == nil {
		t.Fatal("decodeJSON accepted trailing data")
	}
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`a=1`))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := decodeJSON(r, &dst); err == nil {
		t.Fatal("decodeJSON accepted form body")
	}
	big := `{"a":"` + strings.Repeat("x", maxJSONBodyBytes+10) + `"}`
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(big))
	r.Header.Set("Content-Type", "application/json")
	if err := decodeJSON(r, &dst); err == nil {
		t.Fatal("decodeJSON accepted oversized body")
	}

	now := time.Now().UTC()
	if got := formatISO(now); got != now.Format(time.RFC3339) || strings.Contains(got, "+") {
		t.Fatalf("formatISO = %q", got)
	}
	if formatUnixMillisOrEmpty(0) != nil {
		t.Fatal("formatUnixMillisOrEmpty(0) not nil")
	}
	if v := formatUnixMillisOrEmpty(1234); v == nil || *v != 1234 {
		t.Fatalf("formatUnixMillisOrEmpty(1234) = %v", v)
	}
}
