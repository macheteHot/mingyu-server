package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/authn"
)

func clearedSessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == authn.SessionCookieName {
			if c.Value != "" {
				t.Fatalf("cleared cookie value = %q, want empty", c.Value)
			}
			if c.MaxAge >= 0 {
				t.Fatalf("cleared cookie MaxAge = %d, want negative", c.MaxAge)
			}
			if c.Path != "/" {
				t.Fatalf("cleared cookie Path = %q, want /", c.Path)
			}
			return c
		}
	}
	t.Fatalf("response did not clear %s cookie (headers: %v)", authn.SessionCookieName, rec.Header().Values("Set-Cookie"))
	return nil
}

func requestWithCookie(cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	return req
}

func TestLogoutRevokesBuiltinSession(t *testing.T) {
	rig := newBuiltinAuthRig(t)
	cookie := rig.sessionCookie(t, rig.admin.ID, false)

	// The session is valid before logout.
	if u, _, err := rig.srv.authn.AuthenticateRequest(t.Context(), requestWithCookie(cookie)); err != nil || u == nil || u.ID != rig.admin.ID {
		t.Fatalf("AuthenticateRequest before logout = %+v, %v", u, err)
	}

	rec := rig.request(t, http.MethodGet, "/logout", "", cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("GET /logout = %d %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/" {
		t.Fatalf("GET /logout Location = %q, want /", loc)
	}
	clearedSessionCookie(t, rec)

	// The old cookie is no longer accepted and the session row is revoked.
	if _, _, err := rig.srv.authn.AuthenticateRequest(t.Context(), requestWithCookie(cookie)); !errors.Is(err, authn.ErrNoSession) {
		t.Fatalf("AuthenticateRequest after logout err = %v, want ErrNoSession", err)
	}
	raw, _, ok := strings.Cut(cookie.Value, ".")
	if !ok {
		t.Fatalf("session cookie value = %q, want raw.signature", cookie.Value)
	}
	sess, err := rig.store.SessionByTokenHash(t.Context(), authn.HashToken(raw))
	if err != nil {
		t.Fatalf("SessionByTokenHash: %v", err)
	}
	if sess.RevokedAt == "" {
		t.Fatalf("session RevokedAt = %q, want non-empty", sess.RevokedAt)
	}
}

func TestAdminLogoutAPIClearsBuiltinSession(t *testing.T) {
	rig := newBuiltinAuthRig(t)
	cookie := rig.sessionCookie(t, rig.admin.ID, false)

	rec := rig.request(t, http.MethodPost, "/api/admin/logout", "", cookie)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /api/admin/logout = %d %s", rec.Code, rec.Body.String())
	}
	clearedSessionCookie(t, rec)

	raw, _, ok := strings.Cut(cookie.Value, ".")
	if !ok {
		t.Fatalf("session cookie value = %q, want raw.signature", cookie.Value)
	}
	sess, err := rig.store.SessionByTokenHash(t.Context(), authn.HashToken(raw))
	if err != nil {
		t.Fatalf("SessionByTokenHash: %v", err)
	}
	if sess.RevokedAt == "" {
		t.Fatalf("session RevokedAt = %q, want non-empty", sess.RevokedAt)
	}

	// With the old cookie, the request is no longer authenticated.
	if got := rig.srv.currentUser(httptest.NewRecorder(), requestWithCookie(cookie)); got != nil {
		t.Fatalf("currentUser after POST logout = %+v, want nil", got)
	}
}

func TestAdminLogoutAPIWithoutSession(t *testing.T) {
	rig := newBuiltinAuthRig(t)
	rec := rig.request(t, http.MethodPost, "/api/admin/logout", "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /api/admin/logout without session = %d %s", rec.Code, rec.Body.String())
	}
	clearedSessionCookie(t, rec)
}
