package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestHeartbeatUpdatesNowPlaying(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := t.Context()
	st := rig.store

	lib, err := st.DB().Exec(`insert into library(name,root_path,created_at) values('demo','/library','')`)
	if err != nil {
		t.Fatal(err)
	}
	lid, err := lib.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertArtist(ctx, store.Artist{ID: "ar-hb", Name: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAlbum(ctx, store.Album{ID: "al-hb", ArtistID: "ar-hb", CoverArtID: "al-hb", Name: "Album"}); err != nil {
		t.Fatal(err)
	}
	if id, err := st.UpsertTrack(ctx, store.Track{
		ID: "so-hb", LibraryID: int(lid), ArtistID: "ar-hb", AlbumID: "al-hb",
		Title: "Track", FilePath: "private.flac", Duration: 210, DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	} else if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}

	post := func(body string, cookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/player/heartbeat", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie {
			req.AddCookie(rig.cookie)
		}
		w := httptest.NewRecorder()
		rig.srv.ServeHTTP(w, req)
		return w
	}
	if rec := post(`{"id":"so-hb","positionMs":1,"playing":true}`, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth heartbeat = %d", rec.Code)
	}
	if rec := post(`{"id":"so-hb","positionMs":12340,"playing":true}`, true); rec.Code != http.StatusNoContent {
		t.Fatalf("heartbeat = %d %s", rec.Code, rec.Body.String())
	}
	active, cards, err := st.LiveTracks(ctx, time.Now(), rig.user.ID)
	if err != nil || active != 1 || len(cards) != 1 || cards[0].Position != 12.34 || cards[0].CoverURL == nil ||
		*cards[0].CoverURL != "/api/v1/covers/al-hb" {
		t.Fatalf("live = %d %+v %v", active, cards, err)
	}
	if rec := post(`{"id":"so-hb","positionMs":0,"playing":false}`, true); rec.Code != http.StatusNoContent {
		t.Fatalf("paused heartbeat = %d", rec.Code)
	}
	active, _, err = st.LiveTracks(ctx, time.Now(), rig.user.ID)
	if err != nil || active != 0 {
		t.Fatalf("paused active = %d %v", active, err)
	}
	if rec := post(`{"id":"missing","positionMs":0,"playing":true}`, true); rec.Code != http.StatusNotFound {
		t.Fatalf("missing heartbeat = %d", rec.Code)
	}
}
