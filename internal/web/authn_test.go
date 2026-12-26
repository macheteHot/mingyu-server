package web

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/authn"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type builtinAuthRig struct {
	srv   *Server
	store *store.Store
	admin *store.User
}

func newBuiltinAuthRig(t *testing.T) *builtinAuthRig {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	cfg := config.Config{
		TokenKey:      key,
		SessionSecret: "test",
		BaseURL:       "https://music.example.com:3001",
		Auth: config.Auth{
			Mode:            "builtin",
			RPID:            "music.example.com",
			RPName:          "Mingyu",
			Origins:         []string{"https://music.example.com:3001"},
			SessionTTLHours: 1,
		},
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	authSvc := auth.New(st, cfg.TokenBytes())
	srv, err := New(cfg, st, authSvc, nil, nil, nil, nil, "", nil, log)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	admin, err := st.CreateLocalUser(t.Context(), "admin", "Admin", true)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	return &builtinAuthRig{srv: srv, store: st, admin: admin}
}

func (r *builtinAuthRig) sessionCookie(t *testing.T, userID string, needsRebind bool) *http.Cookie {
	t.Helper()
	raw, expires, err := r.srv.authn.CreateSession(t.Context(), userID, "test", "127.0.0.1", needsRebind)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	rec := httptest.NewRecorder()
	r.srv.authn.SetSessionCookie(rec, raw, expires)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != authn.SessionCookieName {
		t.Fatalf("session cookies = %v", cookies)
	}
	return cookies[0]
}

func (r *builtinAuthRig) request(t *testing.T, method, target, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	r.srv.ServeHTTP(rec, req)
	return rec
}

func TestBuiltinInviteLifecycle(t *testing.T) {
	rig := newBuiltinAuthRig(t)
	ctx := t.Context()
	adminCookie := rig.sessionCookie(t, rig.admin.ID, false)

	// Unauthenticated requests are rejected.
	rec := rig.request(t, http.MethodGet, "/api/admin/invites", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d %s", rec.Code, rec.Body.String())
	}

	// Admin starts with an empty invite list.
	rec = rig.request(t, http.MethodGet, "/api/admin/invites", "", adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var list []inviteJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("list json: %v", err)
	}
	if list == nil || len(list) != 0 {
		t.Fatalf("initial list = %#v, want empty array", list)
	}

	// Create an invite and check the one-time token and registration URL.
	rec = rig.request(t, http.MethodPost, "/api/admin/invites",
		`{"purpose":"register","maxUses":1,"expiresInHours":1}`, adminCookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID        string `json:"id"`
		Token     string `json:"token"`
		URL       string `json:"url"`
		Purpose   string `json:"purpose"`
		MaxUses   int    `json:"maxUses"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("create json: %v", err)
	}
	if created.ID == "" || created.Token == "" || created.Purpose != "register" || created.MaxUses != 1 {
		t.Fatalf("created invite = %+v", created)
	}
	if created.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("expiresAt = %d, want in the future", created.ExpiresAt)
	}
	wantURL := "https://music.example.com:3001/register#" + created.Token
	if created.URL != wantURL || !strings.HasSuffix(created.URL, "/register#"+created.Token) {
		t.Fatalf("invite url = %q, want %q", created.URL, wantURL)
	}

	// The new invite appears in the list.
	rec = rig.request(t, http.MethodGet, "/api/admin/invites", "", adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("list after create = %d %s", rec.Code, rec.Body.String())
	}
	list = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("list json: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID || list[0].Revoked || list[0].Purpose != "register" || list[0].MaxUses != 1 {
		t.Fatalf("list after create = %+v", list)
	}

	// Revoking deletes the invite from active use and marks it revoked.
	rec = rig.request(t, http.MethodDelete, "/api/admin/invites/"+created.ID, "", adminCookie)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body.String())
	}
	rec = rig.request(t, http.MethodGet, "/api/admin/invites", "", adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("list after revoke = %d %s", rec.Code, rec.Body.String())
	}
	list = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("list after revoke json: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID || !list[0].Revoked {
		t.Fatalf("list after revoke = %+v", list)
	}
	if _, err := rig.srv.authn.CheckInvite(ctx, created.Token); !errors.Is(err, authn.ErrInvalidInvite) {
		t.Fatalf("revoked invite CheckInvite err = %v, want ErrInvalidInvite", err)
	}
}

func TestBuiltinInviteRequiresAdmin(t *testing.T) {
	rig := newBuiltinAuthRig(t)
	viewer, err := rig.store.CreateLocalUser(t.Context(), "viewer", "Viewer", false)
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	viewerCookie := rig.sessionCookie(t, viewer.ID, false)

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/admin/invites", ""},
		{http.MethodPost, "/api/admin/invites", `{"purpose":"register","maxUses":1,"expiresInHours":1}`},
		{http.MethodDelete, "/api/admin/invites/some-id", ""},
	} {
		rec := rig.request(t, tc.method, tc.path, tc.body, viewerCookie)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s as non-admin = %d %s, want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestBuiltinNeedsRebindSessionRejected(t *testing.T) {
	rig := newBuiltinAuthRig(t)
	rebindCookie := rig.sessionCookie(t, rig.admin.ID, true)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/invites", nil)
	req.AddCookie(rebindCookie)
	if got := rig.srv.currentUser(httptest.NewRecorder(), req); got != nil {
		t.Fatalf("currentUser with needs-rebind session = %+v, want nil", got)
	}

	rec := rig.request(t, http.MethodGet, "/api/admin/invites", "", rebindCookie)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("needs-rebind admin invite list = %d %s, want 401", rec.Code, rec.Body.String())
	}
}

func TestAdminMutationRejectsCrossSite(t *testing.T) {
	rig := newBuiltinAuthRig(t)
	cookie := rig.sessionCookie(t, rig.admin.ID, false)
	req := httptest.NewRequest(http.MethodPost, "/api/admin/invites",
		strings.NewReader(`{"purpose":"register","maxUses":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	rig.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site invite create = %d %s, want 403", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/admin/invites",
		strings.NewReader(`{"purpose":"register","maxUses":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://music.example.com:3001")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	rig.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("same-origin invite create = %d %s", rec.Code, rec.Body.String())
	}
}
