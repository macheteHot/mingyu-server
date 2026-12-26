package apiv1

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/auth"
)

func TestAppHandoffRouteSpecsAndCapability(t *testing.T) {
	routes := appHandoffRoutes()
	if len(routes) != 2 {
		t.Fatalf("app handoff routes = %d want 2", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Tag != TagAuth || spec.Handler == nil || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("incomplete route: %+v", spec)
		}
		key := spec.Method + " " + spec.Pattern
		byKey[key] = spec
	}
	create, ok := byKey["POST /api/v1/auth/app-handoff"]
	if !ok || create.Auth != AuthUser {
		t.Fatalf("create route = %+v", create)
	}
	exchange, ok := byKey["POST /api/v1/auth/app-handoff/exchange"]
	if !ok || exchange.Auth != AuthPublic {
		t.Fatalf("exchange route = %+v", exchange)
	}
	all := map[string]bool{}
	for _, spec := range AllRoutes() {
		all[spec.Method+" "+spec.Pattern] = true
	}
	for key := range byKey {
		if !all[key] {
			t.Fatalf("AllRoutes missing %s", key)
		}
	}

	env := newTestEnv(t)
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("server info = %d %s", rec.Code, rec.Body.String())
	}
	var info ServerInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.Auth.AppHandoff {
		t.Fatalf("server info auth.appHandoff = false: %+v", info.Auth)
	}
}

func TestAppHandoffCreateExchangeAndReuse(t *testing.T) {
	env := newTestEnv(t)
	env.srv.cfg.BaseURL = "https://music.example.com/"

	// Unauthenticated creation is rejected.
	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff", AppHandoffRequest{}, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth create = %d %s", rec.Code, rec.Body.String())
	}

	// Cross-site cookie creation is rejected.
	login := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		DevLoginRequest{Username: "alice"}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("dev login = %d %s", login.Code, login.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range login.Result().Cookies() {
		if c.Name == sessionCookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("dev login did not set session cookie")
	}
	cookieHeaders := http.Header{"Cookie": {sessionCookieName + "=" + cookie.Value}}
	crossSite := http.Header{
		"Cookie":         {sessionCookieName + "=" + cookie.Value},
		"Sec-Fetch-Site": {"cross-site"},
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff", AppHandoffRequest{}, crossSite)
	if rec.Code != http.StatusForbidden || env.decodeError(t, rec).Code != CodeCrossSiteRequest {
		t.Fatalf("cross-site create = %d %s", rec.Code, rec.Body.String())
	}

	// Cookie-authenticated creation returns a code and canonical server URL.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff",
		AppHandoffRequest{Name: "My iPhone"}, cookieHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var created AppHandoffResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Code) < 40 || created.ServerURL != "https://music.example.com" {
		t.Fatalf("created = %+v", created)
	}
	expires, err := time.Parse(time.RFC3339, created.ExpiresAt)
	if err != nil {
		t.Fatalf("expiresAt %q: %v", created.ExpiresAt, err)
	}
	ttl := time.Until(expires)
	if ttl < 110*time.Second || ttl > 125*time.Second {
		t.Fatalf("expiresAt TTL = %s", ttl)
	}

	// Exchange works without cookies/tokens and returns a usable token. An
	// optional name overrides the name bound to the handoff code.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: created.Code, Name: "  My iPad  "}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange = %d %s", rec.Code, rec.Body.String())
	}
	var exchanged AppHandoffExchangeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &exchanged); err != nil {
		t.Fatal(err)
	}
	if exchanged.Token == "" || exchanged.TokenID == "" || exchanged.Username != "alice" || exchanged.ExpiresAt != nil {
		t.Fatalf("exchanged = %+v", exchanged)
	}
	me := env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"Authorization": {"Bearer " + exchanged.Token}})
	if me.Code != http.StatusOK {
		t.Fatalf("me with handoff token = %d %s", me.Code, me.Body.String())
	}
	var profile UserProfile
	if err := json.Unmarshal(me.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.Username != "alice" {
		t.Fatalf("profile = %+v", profile)
	}
	tokens := env.requestNoAuth(t, http.MethodGet, "/api/v1/me/tokens", nil,
		http.Header{"Authorization": {"Bearer " + exchanged.Token}})
	if tokens.Code != http.StatusOK || !strings.Contains(tokens.Body.String(), "My iPad") ||
		strings.Contains(tokens.Body.String(), "My iPhone") ||
		!strings.Contains(tokens.Body.String(), exchanged.TokenID) ||
		!strings.Contains(tokens.Body.String(), `"source":"app_handoff"`) {
		t.Fatalf("tokens = %d %s", tokens.Code, tokens.Body.String())
	}

	// A code can only be exchanged once.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: created.Code}, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("reuse exchange = %d %s", rec.Code, rec.Body.String())
	}

	// Empty body creation uses the default name.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff", nil, cookieHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("create empty body = %d %s", rec.Code, rec.Body.String())
	}
	created = AppHandoffResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: created.Code}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("default-name exchange = %d %s", rec.Code, rec.Body.String())
	}
	var defaultExchanged AppHandoffExchangeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &defaultExchanged); err != nil {
		t.Fatal(err)
	}
	tokens = env.requestNoAuth(t, http.MethodGet, "/api/v1/me/tokens", nil,
		http.Header{"Authorization": {"Bearer " + defaultExchanged.Token}})
	if tokens.Code != http.StatusOK || !strings.Contains(tokens.Body.String(), auth.AppHandoffDefaultName) {
		t.Fatalf("default-name tokens = %d %s", tokens.Code, tokens.Body.String())
	}

	// Expired code is rejected.
	expiredCode := "expired-handoff-code"
	expiredHash := auth.Hash(expiredCode)
	if err := env.store.CreateAppHandoffCode(t.Context(), expiredHash, env.user.ID, "old",
		time.Now().Add(-time.Second).UnixMilli()); err != nil {
		t.Fatalf("create expired code: %v", err)
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: expiredCode}, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("expired exchange = %d %s", rec.Code, rec.Body.String())
	}

	// Validation errors.
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: "   "}, nil); rec.Code != http.StatusUnprocessableEntity ||
		env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("empty code = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		"not-json", http.Header{"Content-Type": {"application/json"}}); rec.Code != http.StatusBadRequest ||
		env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed exchange = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: "any-code", Name: strings.Repeat("x", maxTokenNameLen+1)},
		nil); rec.Code != http.StatusUnprocessableEntity ||
		env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("long exchange name = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff",
		AppHandoffRequest{Name: strings.Repeat("x", maxTokenNameLen+1)}, cookieHeaders); rec.Code != http.StatusUnprocessableEntity ||
		env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("long name = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff",
		"not-json", http.Header{
			"Cookie":       {sessionCookieName + "=" + cookie.Value},
			"Content-Type": {"application/json"},
		}); rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed create = %d %s", rec.Code, rec.Body.String())
	}

	// Invalid code is rejected like expired/used codes.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: "does-not-exist"}, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("invalid exchange = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAppHandoffExchangeRateLimit(t *testing.T) {
	env := newTestEnv(t)
	for i := 0; i < int(appHandoffFailBurst); i++ {
		rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
			AppHandoffExchangeRequest{Code: "bad-code"}, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/app-handoff/exchange",
		AppHandoffExchangeRequest{Code: "bad-code"}, nil)
	if rec.Code != http.StatusTooManyRequests || env.decodeError(t, rec).Code != CodeRateLimited {
		t.Fatalf("rate limited exchange = %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}
}
