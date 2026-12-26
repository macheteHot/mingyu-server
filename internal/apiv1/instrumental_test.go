package apiv1

import (
	"net/http"
	"testing"
)

func TestSongInstrumentalFlagAndLyricsMarker(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	if err := env.lyrics.SetUserInstrumental(ctx, "so-1", env.user.ID, true); err != nil {
		t.Fatalf("set instrumental vote: %v", err)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	song := libDecode[Song](t, rec)
	if !song.Instrumental || song.Temporary {
		t.Fatalf("instrumental song flag = %+v", song)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-2", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if other := libDecode[Song](t, rec); other.Instrumental {
		t.Fatalf("non-instrumental song flag = %+v", other)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil)
	body := lyricsTestDecode(t, rec)
	if !body.Instrumental || body.Request.CanRequest || len(body.Layers) != 1 ||
		len(body.Layers[0].Lines) != 1 || body.Layers[0].Lines[0].Text != "纯音乐，请欣赏" {
		t.Fatalf("instrumental lyrics = %+v", body)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-2/lyrics", nil, nil)
	if other := lyricsTestDecode(t, rec); other.Instrumental {
		t.Fatalf("non-instrumental lyrics = %+v", other)
	}

	// The community vote does not write a stored instrumental placeholder lyric.
	if got, _ := env.store.Lyric(ctx, "so-1"); got != nil {
		t.Fatalf("stored lyric should stay empty: %+v", got)
	}
}
