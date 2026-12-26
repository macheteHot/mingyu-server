package apiv1

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLyricInstrumentalVoting(t *testing.T) {
	env := newTestEnv(t)
	lyricsTestSave(t, env, "so-1", "[00:01.00]Hello\n[00:03.00]World\n", true, "")

	createUserToken := func(name string) string {
		t.Helper()
		u, err := env.store.EnsureDevUser(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		token, _, err := env.auth.CreateToken(t.Context(), u.ID, name+"-test")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	bobToken := createUserToken("bob")
	carolToken := createUserToken("carol")

	putVote := func(token string, body any) *httptest.ResponseRecorder {
		t.Helper()
		return env.request(t, http.MethodPut, "/api/v1/songs/so-1/lyrics/instrumental", body,
			http.Header{"Authorization": {"Bearer " + token}})
	}
	getLyrics := func(token string) LyricsResponse {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
			http.Header{"Authorization": {"Bearer " + token}})
		return lyricsTestDecode(t, rec)
	}
	getSong := func(token string) Song {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil,
			http.Header{"Authorization": {"Bearer " + token}})
		libRequireStatus(t, rec, http.StatusOK)
		return libDecode[Song](t, rec)
	}

	if body := getLyrics(env.token); body.Instrumental || len(body.Layers) != 1 || body.Layers[0].Lines[0].Text != "Hello" {
		t.Fatalf("initial lyrics = %+v", body)
	}

	// Alice votes instrumental. She sees pure music; Bob has no vote yet and
	// follows the majority.
	rec := putVote(env.token, map[string]any{"instrumental": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"instrumental":true`) {
		t.Fatalf("alice vote = %d %s", rec.Code, rec.Body.String())
	}
	aliceLyrics := getLyrics(env.token)
	if !aliceLyrics.Instrumental || aliceLyrics.Request.CanRequest || len(aliceLyrics.Layers) != 1 ||
		aliceLyrics.Layers[0].Lines[0].Text != "纯音乐，请欣赏" {
		t.Fatalf("alice instrumental lyrics = %+v", aliceLyrics)
	}
	if song := getSong(env.token); !song.Instrumental {
		t.Fatalf("alice song should be instrumental: %+v", song)
	}
	if body := getLyrics(bobToken); !body.Instrumental {
		t.Fatalf("bob should follow instrumental majority: %+v", body)
	}

	// Bob votes non-instrumental: he sees his own vote and the normal lyrics,
	// while Alice still sees her own instrumental choice.
	rec = putVote(bobToken, map[string]any{"instrumental": false})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"instrumental":false`) {
		t.Fatalf("bob vote = %d %s", rec.Code, rec.Body.String())
	}
	bobLyrics := getLyrics(bobToken)
	if bobLyrics.Instrumental || len(bobLyrics.Layers) != 1 || bobLyrics.Layers[0].Lines[0].Text != "Hello" {
		t.Fatalf("bob non-instrumental lyrics = %+v", bobLyrics)
	}
	if song := getSong(bobToken); song.Instrumental {
		t.Fatalf("bob song should not be instrumental: %+v", song)
	}
	if !getLyrics(env.token).Instrumental {
		t.Fatal("alice own instrumental vote should remain effective")
	}

	// A tie has no majority; Carol falls back to the stored lyric default
	// (non-instrumental here) while Bob still uses his own vote.
	if body := getLyrics(carolToken); body.Instrumental {
		t.Fatalf("carol tie fallback should be non-instrumental: %+v", body)
	}
	if song := getSong(carolToken); song.Instrumental {
		t.Fatalf("carol tie fallback song: %+v", song)
	}

	// Carol's decision-style vote breaks the tie in favor of instrumental.
	rec = putVote(carolToken, map[string]any{"decision": "instrumental"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"instrumental":true`) {
		t.Fatalf("carol vote = %d %s", rec.Code, rec.Body.String())
	}
	newUser, err := env.store.EnsureDevUser(t.Context(), "dave")
	if err != nil {
		t.Fatal(err)
	}
	daveToken, _, err := env.auth.CreateToken(t.Context(), newUser.ID, "dave-test")
	if err != nil {
		t.Fatal(err)
	}
	if body := getLyrics(daveToken); !body.Instrumental {
		t.Fatalf("new user should follow instrumental majority: %+v", body)
	}
	if body := getLyrics(bobToken); body.Instrumental {
		t.Fatalf("bob own non-instrumental vote should remain: %+v", body)
	}

	// Validation and authentication.
	if rec := putVote(env.token, map[string]any{}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty vote = %d %s", rec.Code, rec.Body.String())
	}
	if rec := putVote(env.token, map[string]any{"decision": "bogus"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad decision = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request(t, http.MethodPut, "/api/v1/songs/so-missing/lyrics/instrumental",
		map[string]any{"instrumental": true}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing song = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPut, "/api/v1/songs/so-1/lyrics/instrumental",
		map[string]any{"instrumental": true}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated vote = %d %s", rec.Code, rec.Body.String())
	}
}
