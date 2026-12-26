package apiv1

import (
	"net/http"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/lyric"
)

func TestSongInstrumentalFlagAndLyricsMarker(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	if err := env.lyrics.ApplyInstrumental(ctx, "so-1", env.user.ID); err != nil {
		t.Fatalf("apply instrumental: %v", err)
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

	// The instrumental source is protected and shows up as a manual version.
	if got, _ := env.store.Lyric(ctx, "so-1"); got == nil || got.Origin != "manual" ||
		got.Source != lyric.SourceInstrumental {
		t.Fatalf("stored instrumental lyric = %+v", got)
	}
}
