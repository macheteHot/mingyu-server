package apiv1

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestDemoLoginAndAdminRestriction(t *testing.T) {
	env := newTestEnv(t)
	env.srv.cfg.DevMode = false
	env.srv.cfg.Auth.Mode = "demo"

	// Server info advertises demo mode and password login.
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("server info = %d %s", rec.Code, rec.Body.String())
	}
	var info ServerInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Auth.Mode != "demo" || !info.Auth.DemoMode || info.Auth.DevMode || info.Auth.Builtin {
		t.Fatalf("demo auth info = %+v", info.Auth)
	}
	foundPassword := false
	for _, m := range info.Auth.Methods {
		if m == "password" {
			foundPassword = true
		}
	}
	if !foundPassword {
		t.Fatalf("demo auth methods = %v, want password", info.Auth.Methods)
	}

	// Wrong credentials are rejected.
	for _, body := range []DemoLoginRequest{
		{Username: DemoUsername, Password: "wrong"},
		{Username: "other", Password: DemoPassword},
		{Username: DemoUsername, Password: ""},
	} {
		rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/demo-login", body, nil)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("demo login %+v = %d %s", body, rec.Code, rec.Body.String())
		}
	}

	// The seeded test user is an administrator; administrator login is forbidden.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/demo-login",
		DemoLoginRequest{Username: env.user.Username, Password: DemoPassword}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin username demo login = %d %s", rec.Code, rec.Body.String())
	}
	// Existing admin API tokens are rejected in demo mode too.
	rec = env.request(t, http.MethodGet, "/api/v1/me", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("admin token in demo mode = %d %s", rec.Code, rec.Body.String())
	}

	// Correct fixed credentials create/sign in the non-admin demo user.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/demo-login",
		DemoLoginRequest{Username: DemoUsername, Password: DemoPassword}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("demo login = %d %s", rec.Code, rec.Body.String())
	}
	var profile UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.Username != DemoUsername || profile.Admin {
		t.Fatalf("demo profile = %+v", profile)
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value == "" {
		t.Fatalf("demo login missing session cookie")
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"Cookie": {sessionCookieName + "=" + cookie.Value}})
	if rec.Code != http.StatusOK {
		t.Fatalf("me with demo cookie = %d %s", rec.Code, rec.Body.String())
	}
	var me UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Username != DemoUsername || me.Admin {
		t.Fatalf("me with demo cookie = %+v", me)
	}

	// If the demo account was promoted to admin it can no longer sign in.
	if _, err := env.store.DB().Exec(`update user set is_admin = 1 where username = ?`, DemoUsername); err != nil {
		t.Fatal(err)
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/demo-login",
		DemoLoginRequest{Username: DemoUsername, Password: DemoPassword}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin demo account login = %d %s", rec.Code, rec.Body.String())
	}
	// Old cookie for that promoted admin account is also rejected.
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"Cookie": {sessionCookieName + "=" + cookie.Value}})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("promoted admin demo cookie = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := env.store.DB().Exec(`update user set is_admin = 0 where username = ?`, DemoUsername); err != nil {
		t.Fatal(err)
	}

	// Demo login is disabled outside demo mode.
	env.srv.cfg.Auth.Mode = "dev"
	env.srv.cfg.DevMode = true
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/demo-login",
		DemoLoginRequest{Username: DemoUsername, Password: DemoPassword}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("demo login outside demo mode = %d %s", rec.Code, rec.Body.String())
	}
}

func TestEnsureDemoUserNeverGrantsAdmin(t *testing.T) {
	env := newTestEnv(t)
	// Existing test env already has an admin user; EnsureDemoUser must still
	// create the demo account as a non-admin.
	u, err := env.store.EnsureDemoUser(t.Context(), DemoUsername)
	if err != nil {
		t.Fatal(err)
	}
	if u.IsAdmin {
		t.Fatalf("EnsureDemoUser granted admin: %+v", u)
	}
	// A promoted account is rejected.
	if _, err := env.store.DB().Exec(`update user set is_admin = 1 where id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.EnsureDemoUser(t.Context(), DemoUsername); err != store.ErrDemoAdminForbidden {
		t.Fatalf("EnsureDemoUser admin err = %v, want ErrDemoAdminForbidden", err)
	}
}
