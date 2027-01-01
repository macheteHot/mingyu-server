package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestProvisionAndManageTokens(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := t.Context()
	s := rig.srv
	s.auth = auth.New(rig.store, make([]byte, 32))
	s.cfg.DevMode = true
	if _, err := rig.store.EnsureDevUser(ctx, "viewer"); err != nil {
		t.Fatal(err)
	}
	cookieFor := func(username string) *http.Cookie {
		t.Helper()
		rec := httptest.NewRecorder()
		s.setSession(rec, username)
		return rec.Result().Cookies()[0]
	}
	call := func(who, method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/admin/"+path, bytes.NewBufferString(body))
		req.AddCookie(cookieFor(who))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s as %s: %d want %d", method, path, who, w.Code, want)
		}
		return w.Body.Bytes()
	}
	call("viewer", "POST", "users", `{"username":"blocked"}`, 403)
	call("alice", "POST", "users", `{"username":"   "}`, 400)
	call("alice", "POST", "users", `{"username":" Panel ","isAdmin":true}`, 200)
	call("alice", "POST", "users", `{"username":"panel"}`, 409)
	user, err := rig.store.UserByUsername(ctx, "Panel")
	if err != nil || user.IsAdmin || user.Issuer != "" || user.Subject != "" {
		t.Fatalf("provision: %+v %v", user, err)
	}
	path := "users/" + user.ID + "/tokens"
	call("viewer", "GET", path, "", 403)
	call("viewer", "POST", path, `{}`, 403)
	var created struct{ ID, Token string }
	if err := json.Unmarshal(call("alice", "POST", path, `{"name":"panel"}`, 201), &created); err != nil || created.Token == "" {
		t.Fatal("expected a new token")
	}
	owner, err := s.auth.AuthenticateAPIKey(ctx, created.Token, "local")
	if err != nil || owner.ID != user.ID {
		t.Fatal("wrong token owner")
	}
	raw := call("alice", "GET", path, "", 200)
	if bytes.Contains(raw, []byte(created.Token)) || !bytes.Contains(raw, []byte(created.ID)) {
		t.Fatal("unexpected token list")
	}
	call("viewer", "PATCH", path+"/"+created.ID, `{"name":"renamed"}`, 403)
	call("alice", "PATCH", path+"/"+created.ID, `{"name":"   "}`, 400)
	call("alice", "PATCH", path+"/"+created.ID, `{"name":"`+strings.Repeat("x", 121)+`"}`, 400)
	renamed := call("alice", "PATCH", path+"/"+created.ID, `{"name":" Panel 2 "}`, 200)
	if !bytes.Contains(renamed, []byte(`"name":"Panel 2"`)) {
		t.Fatalf("rename response = %s", renamed)
	}
	if tok, err := rig.store.Token(ctx, created.ID); err != nil || tok.Name != "Panel 2" {
		t.Fatalf("renamed token = %+v %v", tok, err)
	}
	if raw := call("alice", "GET", path, "", 200); !bytes.Contains(raw, []byte("Panel 2")) {
		t.Fatalf("renamed token missing from list: %s", raw)
	}
	call("alice", "PATCH", "users/"+rig.user.ID+"/tokens/"+created.ID, `{"name":"nope"}`, 404)
	call("viewer", "DELETE", path+"/"+created.ID, "", 403)
	call("alice", "DELETE", "users/"+rig.user.ID+"/tokens/"+created.ID, "", 404)
	call("Panel", "GET", "me", "", 200)
	call("alice", "DELETE", path+"/"+created.ID, "", 204)
	if _, err := s.auth.AuthenticateAPIKey(ctx, created.Token, "local"); err == nil {
		t.Fatal("revoked token accepted")
	}

	// A user can rename and delete their own tokens through /api/admin/tokens.
	var own struct{ ID, Token string }
	if err := json.Unmarshal(call("alice", "POST", "tokens", `{"name":"own"}`, 201), &own); err != nil || own.ID == "" {
		t.Fatal("expected a self token")
	}
	call("alice", "PATCH", "tokens/"+own.ID, `{"name":"own renamed"}`, 200)
	if tok, err := rig.store.Token(ctx, own.ID); err != nil || tok.Name != "own renamed" {
		t.Fatalf("self renamed token = %+v %v", tok, err)
	}
	call("alice", "DELETE", "tokens/"+own.ID, "", 204)
}

func TestUserManagement(t *testing.T) {
	rig := newPlaylistTestRig(t)
	bob, err := rig.store.EnsureDevUser(context.Background(), "bob")
	if err != nil {
		t.Fatalf("bob: %v", err)
	}

	rec := rig.do(t, http.MethodGet, "/api/admin/users", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var list usersJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(list.Users) != 2 || list.SelfID != rig.user.ID {
		t.Fatalf("list = %+v", list)
	}

	// An admin cannot demote or delete themselves.
	body := bytes.NewBufferString(`{"isAdmin":false}`)
	rec = rig.do(t, http.MethodPatch, "/api/admin/users/"+rig.user.ID, body, "application/json")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("self demote = %d", rec.Code)
	}
	rec = rig.do(t, http.MethodDelete, "/api/admin/users/"+rig.user.ID, nil, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("self delete = %d", rec.Code)
	}

	// Promote and demote another account.
	body = bytes.NewBufferString(`{"isAdmin":true}`)
	rec = rig.do(t, http.MethodPatch, "/api/admin/users/"+bob.ID, body, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("promote = %d %s", rec.Code, rec.Body.String())
	}
	updated, _ := rig.store.UserByID(context.Background(), bob.ID)
	if !updated.IsAdmin {
		t.Fatal("bob was not promoted")
	}
	body = bytes.NewBufferString(`{"isAdmin":false}`)
	rec = rig.do(t, http.MethodPatch, "/api/admin/users/"+bob.ID, body, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("demote = %d", rec.Code)
	}
	updated, _ = rig.store.UserByID(context.Background(), bob.ID)
	if updated.IsAdmin {
		t.Fatal("bob was not demoted")
	}

	rec = rig.do(t, http.MethodDelete, "/api/admin/users/"+bob.ID, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := rig.store.UserByID(context.Background(), bob.ID); err == nil {
		t.Fatal("bob still exists")
	}
}

func TestAdminUserAIRecommendationToggle(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := t.Context()
	bob, err := rig.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if err := rig.store.PublishFM(ctx, bob.ID, store.FMMix{}, store.FMBatch{Songs: []store.FMSong{{ID: "so-1", Title: "AI", Source: "local"}}}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SetFMDiscovery(ctx, bob.ID, true); err != nil {
		t.Fatal(err)
	}

	rec := rig.do(t, http.MethodPatch, "/api/admin/users/"+bob.ID, bytes.NewBufferString(`{"aiRecommendationEnabled":true}`), "application/json")
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"aiRecommendationEnabled":true`)) {
		t.Fatalf("enable AI = %d %s", rec.Code, rec.Body.String())
	}
	updated, err := rig.store.UserByID(ctx, bob.ID)
	if err != nil || !updated.AIRecommendationEnabled {
		t.Fatalf("user after enable = %+v err=%v", updated, err)
	}

	// Disabling clears the cached batches and turns discovery off immediately.
	rec = rig.do(t, http.MethodPatch, "/api/admin/users/"+bob.ID, bytes.NewBufferString(`{"aiRecommendationEnabled":false}`), "application/json")
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"aiRecommendationEnabled":false`)) {
		t.Fatalf("disable AI = %d %s", rec.Code, rec.Body.String())
	}
	updated, err = rig.store.UserByID(ctx, bob.ID)
	if err != nil || updated.AIRecommendationEnabled {
		t.Fatalf("user after disable = %+v err=%v", updated, err)
	}
	mix, err := rig.store.FMMix(ctx, bob.ID)
	if err != nil || mix.Discover || len(mix.Batches) != 0 {
		t.Fatalf("FM after disable = %+v err=%v", mix, err)
	}
}
