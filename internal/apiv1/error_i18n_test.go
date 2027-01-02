package apiv1

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestNegotiateErrorLanguage(t *testing.T) {
	cases := map[string]string{
		"":                             "en",
		"zh-CN":                        "zh",
		"zh-Hans-CN,zh;q=0.9,en;q=0.8": "zh",
		"en-US,en;q=0.9,zh;q=0.8":      "en",
		"fr-FR,fr;q=0.9,zh;q=0.7":      "zh",
		"fr-FR":                        "en",
		"zh;q=0":                       "en",
		"ja,en;q=0.5":                  "en",
		"zh_TW":                        "zh",
		"de,zh;q=0.4,en;q=0.6":         "en",
	}
	for header, want := range cases {
		if got := negotiateErrorLanguage(header); got != want {
			t.Errorf("negotiateErrorLanguage(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestErrorMessageLocalization(t *testing.T) {
	env := newTestEnv(t)
	check := func(lang, wantMessage string) {
		t.Helper()
		headers := http.Header{}
		if lang != "" {
			headers.Set("Accept-Language", lang)
		}
		rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, headers)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var body ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != CodeInvalidToken || body.Error.Message != wantMessage {
			t.Fatalf("Accept-Language=%q error = %+v", lang, body.Error)
		}
	}
	check("zh-CN", "登录凭证缺失或无效")
	check("en-US", "Missing or invalid bearer token")
	check("", "Missing or invalid bearer token")

	// Dynamic message prefixes are localized while keeping the suffix.
	rec := env.request(t, http.MethodGet, "/api/v1/search?query=x&source=podcast", nil,
		http.Header{"Accept-Language": {"zh-CN"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad source status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Message != "未知的搜索源: podcast" {
		t.Fatalf("dynamic localized message = %q", body.Error.Message)
	}

	// Playlist duplicate errors follow the same Accept-Language negotiation.
	for lang, want := range map[string]string{
		"zh-CN": "歌曲重复或已在歌单中",
		"en-US": "Duplicate song id",
	} {
		rec = env.request(t, http.MethodPost, "/api/v1/playlists",
			CreatePlaylistRequest{Name: "dup", SongIDs: []string{"so-1", "so-1"}},
			http.Header{"Accept-Language": {lang}})
		if rec.Code != http.StatusConflict {
			t.Fatalf("duplicate create lang=%q status = %d body=%s", lang, rec.Code, rec.Body.String())
		}
		var dupBody ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &dupBody); err != nil {
			t.Fatal(err)
		}
		if dupBody.Error.Message != want {
			t.Fatalf("duplicate create lang=%q message = %q, want %q", lang, dupBody.Error.Message, want)
		}
	}
	rec = env.request(t, http.MethodPost, "/api/v1/playlists/"+env.playlistID+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-1"}},
		http.Header{"Accept-Language": {"zh-CN"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate add status = %d body=%s", rec.Code, rec.Body.String())
	}
	var addBody ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &addBody); err != nil {
		t.Fatal(err)
	}
	if addBody.Error.Message != "歌曲已在歌单中或重复" {
		t.Fatalf("duplicate add message = %q", addBody.Error.Message)
	}

	// Media failures follow the caller's language as well.
	if got := localizeErrorMessage("zh", "Cannot play track"); got != "无法播放歌曲" {
		t.Fatalf("localized media error = %q", got)
	}
	if got := localizeErrorMessage("en", "Cannot play track"); got != "Cannot play track" {
		t.Fatalf("english media error = %q", got)
	}
}
