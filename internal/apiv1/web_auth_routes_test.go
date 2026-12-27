package apiv1

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/online"
)

func TestWebAuthServerInfoFlags(t *testing.T) {
	env := newTestEnv(t)

	load := func() ServerInfo {
		t.Helper()
		rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("server info status = %d body=%s", rec.Code, rec.Body.String())
		}
		var info ServerInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info
	}

	info := load()
	if !info.Auth.DevMode || info.Auth.Mode != "dev" {
		t.Fatalf("dev server auth flags = %+v", info.Auth)
	}
}

func TestWebAuthDevLoginCookieAndLogout(t *testing.T) {
	env := newTestEnv(t)

	sessionCookieOf := func(rec *httptest.ResponseRecorder) *http.Cookie {
		t.Helper()
		for _, c := range rec.Result().Cookies() {
			if c.Name == sessionCookieName {
				return c
			}
		}
		return nil
	}

	// New user via trimmed username.
	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		DevLoginRequest{Username: "  bob  "}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dev login status = %d body=%s", rec.Code, rec.Body.String())
	}
	var profile UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.ID == "" || profile.Username != "bob" || profile.Admin || profile.HasAvatar {
		t.Fatalf("dev login profile = %+v", profile)
	}
	cookie := sessionCookieOf(rec)
	if cookie == nil || cookie.Value == "" {
		t.Fatalf("dev login Set-Cookie = %v", rec.Header().Values("Set-Cookie"))
	}
	if cookie.Path != "/" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode ||
		cookie.MaxAge != int((12*time.Hour).Seconds()) || cookie.Secure {
		t.Fatalf("dev login cookie = %+v", cookie)
	}
	// Cookie payload is "username|unix expiry" signed with HMAC-SHA256 and is
	// accepted by the shared /api/v1 session auth.
	enc, sig, ok := strings.Cut(cookie.Value, ".")
	if !ok {
		t.Fatalf("cookie value = %q", cookie.Value)
	}
	payload, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		t.Fatalf("decode cookie payload: %v", err)
	}
	username, expStr, ok := strings.Cut(string(payload), "|")
	if !ok || username != "bob" || sig == "" || expStr == "" {
		t.Fatalf("cookie payload = %q sig=%q", payload, sig)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"Cookie": {sessionCookieName + "=" + cookie.Value}})
	if rec.Code != http.StatusOK {
		t.Fatalf("me with dev login cookie = %d %s", rec.Code, rec.Body.String())
	}
	var me UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.ID != profile.ID || me.Username != "bob" {
		t.Fatalf("me with cookie = %+v want %+v", me, profile)
	}

	// Existing built-in admin keeps admin privileges.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		DevLoginRequest{Username: "alice"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("alice dev login = %d %s", rec.Code, rec.Body.String())
	}
	profile = UserProfile{}
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.Username != "alice" || !profile.Admin {
		t.Fatalf("alice profile = %+v", profile)
	}

	// Secure cookie follows BaseURL https.
	env.srv.cfg.BaseURL = "https://music.example.com"
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		DevLoginRequest{Username: "carol"}, nil)
	cookie = sessionCookieOf(rec)
	if rec.Code != http.StatusOK || cookie == nil || !cookie.Secure {
		t.Fatalf("https dev login = %d cookie=%+v", rec.Code, cookie)
	}
	env.srv.cfg.BaseURL = ""

	// Validation failures.
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		DevLoginRequest{Username: "   "}, nil); rec.Code != http.StatusUnprocessableEntity ||
		env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("empty username = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		"not-json", http.Header{"Content-Type": {"application/json"}}); rec.Code != http.StatusBadRequest ||
		env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed login = %d %s", rec.Code, rec.Body.String())
	}

	// Logout clears the cookie and works without auth.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/logout", nil, nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("logout = %d body=%q", rec.Code, rec.Body.String())
	}
	cookie = sessionCookieOf(rec)
	if cookie == nil || cookie.Value != "" || cookie.MaxAge >= 0 {
		t.Fatalf("logout cookie = %+v", cookie)
	}

	// Disabled outside DevMode.
	env.srv.cfg.DevMode = false
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		DevLoginRequest{Username: "alice"}, nil)
	if rec.Code != http.StatusForbidden || env.decodeError(t, rec).Code != CodeForbidden {
		t.Fatalf("disabled dev login = %d %s", rec.Code, rec.Body.String())
	}
}

func webAuthAvatarUpload(t *testing.T, env *testEnv, field string, content []byte, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if field != "" {
		part, err := mw.CreateFormFile(field, "avatar.jpg")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Content-Type": {mw.FormDataContentType()}}
	if auth {
		return env.request(t, http.MethodPost, "/api/v1/me/avatar", buf.Bytes(), headers)
	}
	return env.requestNoAuth(t, http.MethodPost, "/api/v1/me/avatar", buf.Bytes(), headers)
}

func TestWebAuthAvatarUploadDelete(t *testing.T) {
	env := newTestEnv(t)
	img := []byte("\xff\xd8\xff\xe0avatar-upload-jpeg\xff\xd9")

	rec := webAuthAvatarUpload(t, env, "avatar", img, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("avatar upload = %d %s", rec.Code, rec.Body.String())
	}
	var profile UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if !profile.HasAvatar || profile.AvatarVersion == nil || *profile.AvatarVersion <= 0 {
		t.Fatalf("avatar upload profile = %+v", profile)
	}
	path := libraryfs.AvatarPath(env.srv.avatarsDir, env.user.ID)
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, img) {
		t.Fatalf("stored avatar = %q err=%v", data, err)
	}

	// GET /me and GET /me/avatar agree.
	rec = env.request(t, http.MethodGet, "/api/v1/me", nil, nil)
	profile = UserProfile{}
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil || !profile.HasAvatar || profile.AvatarVersion == nil {
		t.Fatalf("me after avatar = %+v err=%v", profile, err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me/avatar", nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), img) {
		t.Fatalf("get avatar = %d %q", rec.Code, rec.Body.String())
	}

	// Bad uploads and auth.
	bad := []struct {
		name  string
		field string
		data  []byte
		auth  bool
		code  int
	}{
		{"not jpeg", "avatar", []byte("not an image"), true, http.StatusBadRequest},
		{"missing field", "other", img, true, http.StatusBadRequest},
		{"unauthenticated", "avatar", img, false, http.StatusUnauthorized},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			rec := webAuthAvatarUpload(t, env, tc.field, tc.data, tc.auth)
			if rec.Code != tc.code {
				t.Fatalf("%s status = %d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// Delete is idempotent and clears avatar info.
	rec = env.request(t, http.MethodDelete, "/api/v1/me/avatar", nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete avatar = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("avatar still exists after delete: %v", err)
	}
	if rec := env.request(t, http.MethodGet, "/api/v1/me/avatar", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted avatar = %d", rec.Code)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me", nil, nil)
	profile = UserProfile{}
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil || profile.HasAvatar || profile.AvatarVersion != nil {
		t.Fatalf("me after avatar delete = %+v err=%v", profile, err)
	}
	if rec := env.request(t, http.MethodDelete, "/api/v1/me/avatar", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("second delete avatar = %d", rec.Code)
	}
	if rec := env.requestNoAuth(t, http.MethodDelete, "/api/v1/me/avatar", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth delete avatar = %d", rec.Code)
	}
}

func TestWebAuthListening(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	mustPlay := func(id string, at time.Time) {
		t.Helper()
		if err := env.store.RecordPlayV1(ctx, env.user.ID, id, at); err != nil {
			t.Fatalf("record play %s: %v", id, err)
		}
	}
	mustStar := func(id string) {
		t.Helper()
		if err := env.store.SetStarV1(ctx, env.user.ID, "track", id, true); err != nil {
			t.Fatalf("star %s: %v", id, err)
		}
	}

	mustPlay("so-1", base)
	mustPlay("so-1", base.Add(time.Minute))
	mustPlay("so-2", base.Add(2*time.Minute))
	mustPlay("so-3", base.Add(3*time.Minute))
	mustPlay("so-3", base.Add(4*time.Minute))
	mustPlay("so-3", base.Add(5*time.Minute))
	mustStar("so-1")
	mustStar("so-2")

	pt, err := env.store.EnsurePluginTrack(ctx, "example", "ex", "previewvid", "Preview Song", "Preview Artist", 90)
	if err != nil {
		t.Fatalf("reserve plugin track: %v", err)
	}
	previewID := pt.ID
	mustStar(previewID)
	mustPlay(previewID, base.Add(6*time.Minute))

	getListening := func(query string) Paginated[Song] {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/me/listening"+query, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("listening %s = %d %s", query, rec.Code, rec.Body.String())
		}
		var page Paginated[Song]
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Items == nil {
			t.Fatalf("listening %s returned null items", query)
		}
		return page
	}

	history := getListening("?kind=history")
	wantOrder := []string{previewID, "so-3", "so-2", "so-1"}
	if history.Total != 4 || history.Offset != 0 || history.Limit != 20000 || len(history.Items) != len(wantOrder) {
		t.Fatalf("history page = %+v", history)
	}
	for i, want := range wantOrder {
		if history.Items[i].ID != want {
			t.Fatalf("history[%d] = %s want %s", i, history.Items[i].ID, want)
		}
	}

	localSong := history.Items[1] // so-3
	if localSong.Title != "Song Three" || localSong.Artist != "Artist Two" || localSong.Album != "Album Two" ||
		localSong.CoverArt != env.coverRef("al-2") || localSong.Duration != 220 || localSong.Source != "local" ||
		!localSong.Streamable || localSong.PlayCount != 3 ||
		localSong.LastPlayedAt == nil || *localSong.LastPlayedAt != base.Add(5*time.Minute).Format(time.RFC3339) ||
		localSong.Starred || len(localSong.Genres) != 1 || localSong.Genres[0].Name != "Jazz" {
		t.Fatalf("local listening song = %+v", localSong)
	}
	starred := history.Items[3] // so-1
	if starred.ID != "so-1" || !starred.Starred || starred.PlayCount != 2 ||
		starred.LastPlayedAt == nil || *starred.LastPlayedAt != base.Add(time.Minute).Format(time.RFC3339) {
		t.Fatalf("starred listening song = %+v", starred)
	}
	preview := history.Items[0]
	if preview.ID != previewID || preview.Title != "Preview Song" || preview.Artist != "Preview Artist" ||
		preview.Duration != 90 || preview.Source != "example" || !preview.Streamable ||
		!preview.Temporary || preview.MetadataPending || preview.DownloadState != "" ||
		!preview.Starred || preview.PlayCount != 1 ||
		preview.LastPlayedAt == nil || *preview.LastPlayedAt != base.Add(6*time.Minute).Format(time.RFC3339) ||
		preview.Genres == nil {
		t.Fatalf("preview listening song = %+v", preview)
	}

	// SongList (other endpoints) now carries annotation play counts and last played.
	rec := env.request(t, http.MethodGet, "/api/v1/favorites/songs", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("favorites songs = %d %s", rec.Code, rec.Body.String())
	}
	var favPage Paginated[Song]
	if err := json.Unmarshal(rec.Body.Bytes(), &favPage); err != nil {
		t.Fatal(err)
	}
	foundFav := false
	for _, s := range favPage.Items {
		if s.ID == "so-1" {
			foundFav = true
			if s.PlayCount != 2 || s.LastPlayedAt == nil || *s.LastPlayedAt != base.Add(time.Minute).Format(time.RFC3339) {
				t.Fatalf("favorites so-1 = %+v", s)
			}
		}
	}
	if !foundFav {
		t.Fatalf("favorites did not include so-1: %+v", favPage.Items)
	}

	favorites := getListening("?kind=favorites")
	if len(favorites.Items) != 3 {
		t.Fatalf("favorites listening = %+v", favorites)
	}
	favIDs := map[string]bool{}
	for _, s := range favorites.Items {
		favIDs[s.ID] = true
		if !s.Starred {
			t.Fatalf("favorite item not starred: %+v", s)
		}
	}
	for _, id := range []string{"so-1", "so-2", previewID} {
		if !favIDs[id] {
			t.Fatalf("favorites missing %s: %+v", id, favorites.Items)
		}
	}

	frequent := getListening("?kind=frequent")
	freqOrder := []string{"so-3", "so-1", previewID, "so-2"}
	if len(frequent.Items) != len(freqOrder) {
		t.Fatalf("frequent listening = %+v", frequent)
	}
	for i, want := range freqOrder {
		if frequent.Items[i].ID != want {
			t.Fatalf("frequent[%d] = %s want %s", i, frequent.Items[i].ID, want)
		}
	}

	// Pagination/offset.
	page := getListening("?kind=history&limit=2&offset=1")
	if page.Offset != 1 || page.Limit != 2 || page.Total != 4 || len(page.Items) != 2 ||
		page.Items[0].ID != "so-3" || page.Items[1].ID != "so-2" {
		t.Fatalf("history page limit/offset = %+v", page)
	}
	page = getListening("?kind=history&limit=2&offset=3")
	if page.Total != 4 || len(page.Items) != 1 || page.Items[0].ID != "so-1" {
		t.Fatalf("history last page = %+v", page)
	}
	// Limit cap.
	page = getListening("?kind=history&limit=99999")
	if page.Limit != 20000 || len(page.Items) != 4 {
		t.Fatalf("history capped limit = %+v", page)
	}
	// Default kind is new: only library tracks, no plugin temporary songs.
	page = getListening("")
	if len(page.Items) != 3 {
		t.Fatalf("default listening = %+v", page)
	}
	// Unplayed is empty and encodes as [] not null.
	rec = env.request(t, http.MethodGet, "/api/v1/me/listening?kind=unplayed", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("unplayed listening = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request(t, http.MethodGet, "/api/v1/me/listening?kind=radio&limit=5", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("radio listening = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request(t, http.MethodGet, "/api/v1/me/listening?kind=bogus", nil, nil); rec.Code != http.StatusUnprocessableEntity ||
		env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("invalid listening kind = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/me/listening?kind=history", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth listening = %d", rec.Code)
	}
}

func TestWebAuthStarsAndFrequentArtists(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	// Empty star map encodes as {}.
	rec := env.request(t, http.MethodGet, "/api/v1/me/stars", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stars status = %d %s", rec.Code, rec.Body.String())
	}
	var stars StarsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stars); err != nil {
		t.Fatal(err)
	}
	if stars.Stars == nil || len(stars.Stars) != 0 {
		t.Fatalf("empty stars = %+v body=%s", stars, rec.Body.String())
	}

	// Virtual IDs and local IDs all map to the canonical edit id.
	if err := env.store.SetStarV1(ctx, env.user.ID, "track", "ex:vid1", true); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetStarV1(ctx, env.user.ID, "track", "so-2", true); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me/stars", nil, nil)
	stars = StarsResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &stars); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"ex:vid1": "so-1", "so-1": "so-1", "so-2": "so-2", "ex:vid2": "so-2",
	} {
		if got := stars.Stars[key]; got != want {
			t.Fatalf("stars[%q] = %q want %q (all=%v)", key, got, want, stars.Stars)
		}
	}
	if rec := env.request(t, http.MethodDelete, "/api/v1/favorites/songs/so-2", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("unstar so-2 = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me/stars", nil, nil)
	stars = StarsResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &stars); err != nil {
		t.Fatal(err)
	}
	if _, ok := stars.Stars["so-2"]; ok {
		t.Fatalf("so-2 still starred: %v", stars.Stars)
	}
	if stars.Stars["ex:vid1"] != "so-1" {
		t.Fatalf("so-1 alias missing after unstar: %v", stars.Stars)
	}

	// Frequent artists before any plays is an empty, non-null list.
	loadArtists := func(query string) ItemsOnly[ArtistSummary] {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/me/frequent-artists"+query, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("frequent artists %s = %d %s", query, rec.Code, rec.Body.String())
		}
		var out ItemsOnly[ArtistSummary]
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Items == nil {
			t.Fatalf("frequent artists %s returned null items", query)
		}
		return out
	}
	if empty := loadArtists(""); len(empty.Items) != 0 {
		t.Fatalf("initial frequent artists = %+v", empty)
	}

	base := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for i, id := range []string{"so-1", "so-1", "so-3"} {
		if err := env.store.RecordPlayV1(ctx, env.user.ID, id, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	artists := loadArtists("")
	if len(artists.Items) != 2 {
		t.Fatalf("frequent artists = %+v", artists)
	}
	if a := artists.Items[0]; a.ID != "ar-1" || a.Name != "Artist One" || a.CoverArt != "" ||
		a.AlbumCount != 1 || a.SongCount != 2 {
		t.Fatalf("first frequent artist = %+v", a)
	}
	if a := artists.Items[1]; a.ID != "ar-2" || a.Name != "Artist Two" || a.CoverArt != "" ||
		a.AlbumCount != 1 || a.SongCount != 1 {
		t.Fatalf("second frequent artist = %+v", a)
	}
	if limited := loadArtists("?limit=1"); len(limited.Items) != 1 || limited.Items[0].ID != "ar-1" {
		t.Fatalf("limited frequent artists = %+v", limited)
	}
	if capped := loadArtists("?limit=999"); len(capped.Items) != 2 {
		t.Fatalf("capped frequent artists = %+v", capped)
	}
	for _, query := range []string{"?limit=0", "?limit=abc"} {
		rec := env.request(t, http.MethodGet, "/api/v1/me/frequent-artists"+query, nil, nil)
		if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
			t.Fatalf("frequent artists %s = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	if rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/me/frequent-artists", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth frequent artists = %d", rec.Code)
	}
}

func TestWebAuthTokens(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	listTokens := func() []TokenDTO {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/me/tokens", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list tokens = %d %s", rec.Code, rec.Body.String())
		}
		var out ItemsOnly[TokenDTO]
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Items == nil {
			t.Fatal("list tokens returned null items")
		}
		return out.Items
	}

	initial := listTokens()
	if len(initial) != 1 || initial[0].Name != "test" || initial[0].Prefix == "" || initial[0].CreatedAt == "" {
		t.Fatalf("initial tokens = %+v", initial)
	}

	rec := env.request(t, http.MethodPost, "/api/v1/me/tokens",
		CreateTokenRequest{Name: "  Pixel 7  "}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token = %d %s", rec.Code, rec.Body.String())
	}
	var created CreatedTokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Name != "Pixel 7" || created.Token == "" ||
		created.Prefix == "" || created.CreatedAt == "" {
		t.Fatalf("created token = %+v", created)
	}

	// Plaintext token works immediately.
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil,
		http.Header{"X-API-Key": {created.Token}})
	if rec.Code != http.StatusOK {
		t.Fatalf("created token auth = %d %s", rec.Code, rec.Body.String())
	}
	var me UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || me.Username != "alice" {
		t.Fatalf("created token me = %+v err=%v", me, err)
	}

	listed := listTokens()
	if len(listed) != 2 {
		t.Fatalf("tokens after create = %+v", listed)
	}
	found := false
	for _, tok := range listed {
		if tok.ID == created.ID {
			found = true
			if tok.Name != created.Name || tok.Prefix != created.Prefix || tok.CreatedAt != created.CreatedAt {
				t.Fatalf("listed created token = %+v want %+v", tok, created)
			}
		}
	}
	if !found {
		t.Fatalf("created token missing from list: %+v", listed)
	}

	// Rename own token.
	rec = env.request(t, http.MethodPatch, "/api/v1/me/tokens/"+created.ID,
		RenameTokenRequest{Name: "  Pixel 7 Pro  "}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename token = %d %s", rec.Code, rec.Body.String())
	}
	var renamed TokenDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &renamed); err != nil {
		t.Fatal(err)
	}
	if renamed.ID != created.ID || renamed.Name != "Pixel 7 Pro" || renamed.Prefix != created.Prefix ||
		renamed.CreatedAt != created.CreatedAt {
		t.Fatalf("renamed token = %+v", renamed)
	}
	row, err := env.store.Token(ctx, created.ID)
	if err != nil || row.Name != "Pixel 7 Pro" {
		t.Fatalf("stored renamed token = %+v err=%v", row, err)
	}
	for _, tc := range []struct {
		name string
		body any
		code int
		err  string
	}{
		{"empty rename", RenameTokenRequest{Name: "   "}, http.StatusUnprocessableEntity, CodeValidationFailed},
		{"long rename", RenameTokenRequest{Name: strings.Repeat("a", maxTokenNameLen+1)}, http.StatusUnprocessableEntity, CodeValidationFailed},
		{"malformed rename", "not-json", http.StatusBadRequest, CodeBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.name == "malformed rename" {
				headers.Set("Content-Type", "application/json")
			}
			rec := env.request(t, http.MethodPatch, "/api/v1/me/tokens/"+created.ID, tc.body, headers)
			if rec.Code != tc.code || env.decodeError(t, rec).Code != tc.err {
				t.Fatalf("%s = %d %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
	if rec := env.requestNoAuth(t, http.MethodPatch, "/api/v1/me/tokens/"+created.ID,
		RenameTokenRequest{Name: "x"}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth rename token = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodPatch, "/api/v1/me/tokens/no-such-token",
		RenameTokenRequest{Name: "x"}, nil); rec.Code != http.StatusNotFound ||
		env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("rename missing token = %d %s", rec.Code, rec.Body.String())
	}

	// Validation errors.
	for _, tc := range []struct {
		name string
		body any
		code int
		err  string
	}{
		{"empty name", CreateTokenRequest{Name: "   "}, http.StatusUnprocessableEntity, CodeValidationFailed},
		{"long name", CreateTokenRequest{Name: strings.Repeat("a", maxTokenNameLen+1)}, http.StatusUnprocessableEntity, CodeValidationFailed},
		{"malformed", "not-json", http.StatusBadRequest, CodeBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.name == "malformed" {
				headers.Set("Content-Type", "application/json")
			}
			rec := env.request(t, http.MethodPost, "/api/v1/me/tokens", tc.body, headers)
			if rec.Code != tc.code || env.decodeError(t, rec).Code != tc.err {
				t.Fatalf("%s = %d %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/me/tokens",
		CreateTokenRequest{Name: "x"}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth create token = %d", rec.Code)
	}

	// Delete own token.
	rec = env.request(t, http.MethodDelete, "/api/v1/me/tokens/"+created.ID, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete token = %d %s", rec.Code, rec.Body.String())
	}
	if got := listTokens(); len(got) != 1 || got[0].ID == created.ID {
		t.Fatalf("tokens after delete = %+v", got)
	}
	if rec := env.request(t, http.MethodDelete, "/api/v1/me/tokens/"+created.ID, nil, nil); rec.Code != http.StatusNotFound ||
		env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("delete missing token = %d %s", rec.Code, rec.Body.String())
	}

	// Another user's token is reported as 404 and is not deleted.
	bob, err := env.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	_, bobTokenID, err := env.auth.CreateToken(ctx, bob.ID, "bob-token")
	if err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodPatch, "/api/v1/me/tokens/"+bobTokenID,
		RenameTokenRequest{Name: "hijacked"}, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("rename foreign token = %d %s", rec.Code, rec.Body.String())
	}
	if bobToken, err := env.store.Token(ctx, bobTokenID); err != nil || bobToken.Name != "bob-token" {
		t.Fatalf("foreign token was renamed: %+v %v", bobToken, err)
	}
	rec = env.request(t, http.MethodDelete, "/api/v1/me/tokens/"+bobTokenID, nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("delete foreign token = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := env.store.Token(ctx, bobTokenID); err != nil {
		t.Fatalf("foreign token was deleted: %v", err)
	}
	if rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/me/tokens", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth list tokens = %d", rec.Code)
	}
}

func TestWebAuthFavoritesVirtualStars(t *testing.T) {
	env := newTestEnv(t)

	// Online disabled: virtual ids are not found.
	rec := env.request(t, http.MethodPut, "/api/v1/favorites/songs/ex:virtual1", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("virtual star with online disabled = %d %s", rec.Code, rec.Body.String())
	}

	// Enable online sources (no external commands are invoked for ex: stars).
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	startFakeSourcePlugin(t, env.store)
	env.srv.online = online.New(config.External{
		Enabled:     true,
		DownloadDir: "music",
	}, env.dataDir, env.libraryRoot, env.store, nil, nil, nil, log)

	starsOf := func() map[string]string {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/me/stars", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("stars = %d %s", rec.Code, rec.Body.String())
		}
		var out StarsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Stars
	}

	for _, id := range []string{"ex:virtual1"} {
		rec := env.request(t, http.MethodPut, "/api/v1/favorites/songs/"+id, nil, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("virtual star %s = %d %s", id, rec.Code, rec.Body.String())
		}
		stars := starsOf()
		canonical := stars[id]
		if !strings.HasPrefix(canonical, store.PluginTrackPrefix) || stars[canonical] != canonical {
			t.Fatalf("stars after virtual star %s = %v", id, stars)
		}
		rec = env.request(t, http.MethodDelete, "/api/v1/favorites/songs/"+id, nil, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("virtual unstar %s = %d %s", id, rec.Code, rec.Body.String())
		}
		stars = starsOf()
		if _, ok := stars[id]; ok {
			t.Fatalf("virtual id %s still starred: %v", id, stars)
		}
		if _, ok := stars[canonical]; ok {
			t.Fatalf("canonical id %s still starred: %v", canonical, stars)
		}
	}

	// Unknown non-virtual ids still return 404.
	if rec := env.request(t, http.MethodPut, "/api/v1/favorites/songs/so-unknown", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown local star = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWebAuthRouteRegistry(t *testing.T) {
	want := []struct {
		method, pattern, tag string
		auth                 AuthMode
		hasBody              bool
		statuses             []int
	}{
		{http.MethodPost, "/api/v1/auth/dev-login", TagAuth, AuthPublic, true, []int{200, 400, 403, 422, 500}},
		{http.MethodPost, "/api/v1/auth/logout", TagAuth, AuthPublic, false, []int{204}},
		{http.MethodPost, "/api/v1/me/avatar", TagMe, AuthUser, false, []int{200, 400, 401, 403, 500}},
		{http.MethodDelete, "/api/v1/me/avatar", TagMe, AuthUser, false, []int{204, 401, 403, 500}},
		{http.MethodGet, "/api/v1/me/listening", TagPlayback, AuthUser, false, []int{200, 401, 403, 422, 500}},
		{http.MethodGet, "/api/v1/me/listening/stats", TagPlayback, AuthUser, false, []int{200, 401, 403, 404, 422, 500}},
		{http.MethodGet, "/api/v1/me/stars", TagFavorites, AuthUser, false, []int{200, 401, 403, 500}},
		{http.MethodGet, "/api/v1/me/frequent-artists", TagLibrary, AuthUser, false, []int{200, 401, 403, 422, 500}},
		{http.MethodGet, "/api/v1/me/tokens", TagAuth, AuthUser, false, []int{200, 401, 403, 500}},
		{http.MethodPost, "/api/v1/me/tokens", TagAuth, AuthUser, true, []int{201, 400, 401, 403, 422, 500}},
		{http.MethodPatch, "/api/v1/me/tokens/{id}", TagAuth, AuthUser, true, []int{200, 400, 401, 403, 404, 422, 500}},
		{http.MethodDelete, "/api/v1/me/tokens/{id}", TagAuth, AuthUser, false, []int{204, 401, 403, 404, 500}},
	}

	specs := map[string]RouteSpec{}
	for _, spec := range AllRoutes() {
		specs[spec.Method+" "+spec.Pattern] = spec
	}
	for _, tc := range want {
		key := tc.method + " " + tc.pattern
		spec, ok := specs[key]
		if !ok {
			t.Fatalf("missing route %s", key)
		}
		if spec.Handler == nil || spec.Tag != tc.tag || spec.Auth != tc.auth ||
			spec.Summary == "" || spec.Description == "" || len(spec.ResponseTypes) == 0 {
			t.Fatalf("incomplete route %s: %+v", key, spec)
		}
		if (spec.RequestType != nil) != tc.hasBody {
			t.Fatalf("route %s RequestType = %T want body=%v", key, spec.RequestType, tc.hasBody)
		}
		statuses := map[int]bool{}
		for _, resp := range spec.ResponseTypes {
			statuses[resp.Status] = true
			if resp.Description == "" {
				t.Fatalf("route %s response %d missing description", key, resp.Status)
			}
		}
		for _, status := range tc.statuses {
			if !statuses[status] {
				t.Fatalf("route %s missing response status %d: %+v", key, status, spec.ResponseTypes)
			}
		}
	}

	// Query/path parameter metadata.
	queryNames := func(spec RouteSpec) map[string]bool {
		out := map[string]bool{}
		for _, p := range spec.QueryParams {
			out[p.Name] = true
		}
		return out
	}
	listening := specs["GET /api/v1/me/listening"]
	for _, name := range []string{"kind", "limit", "offset"} {
		if !queryNames(listening)[name] {
			t.Fatalf("listening missing query param %s", name)
		}
	}
	listeningStats := specs["GET /api/v1/me/listening/stats"]
	for _, name := range []string{"from", "to", "songId"} {
		if !queryNames(listeningStats)[name] {
			t.Fatalf("listening stats missing query param %s", name)
		}
	}
	if !queryNames(specs["GET /api/v1/me/frequent-artists"])["limit"] {
		t.Fatal("frequent-artists missing limit query param")
	}
	deleteToken := specs["DELETE /api/v1/me/tokens/{id}"]
	if len(deleteToken.PathParams) != 1 || deleteToken.PathParams[0].Name != "id" {
		t.Fatalf("delete token path params = %+v", deleteToken.PathParams)
	}
	renameToken := specs["PATCH /api/v1/me/tokens/{id}"]
	if len(renameToken.PathParams) != 1 || renameToken.PathParams[0].Name != "id" {
		t.Fatalf("rename token path params = %+v", renameToken.PathParams)
	}

	// Response DTO shapes documented for the listening/stars/token/list routes.
	if _, ok := specs["GET /api/v1/me/stars"].ResponseTypes[0].Type.(StarsResponse); !ok {
		t.Fatalf("stars response type = %T", specs["GET /api/v1/me/stars"].ResponseTypes[0].Type)
	}
}
