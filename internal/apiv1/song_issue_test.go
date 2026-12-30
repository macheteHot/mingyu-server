package apiv1

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestSongIssueReportEndpoint(t *testing.T) {
	env := newTestEnv(t)
	trackID := "so-1"

	rec := env.request(t, http.MethodPost, "/api/v1/songs/"+trackID+"/report",
		map[string]any{"note": "音频和歌曲信息对不上"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("report status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp SongIssueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted {
		t.Fatalf("report response = %+v", resp)
	}
	issues, err := env.store.ListSongIssues(t.Context(), store.SongIssueOpen, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || issues[0].TrackID != trackID || issues[0].ReportCount != 1 ||
		issues[0].Reports[0].Note != "音频和歌曲信息对不上" {
		t.Fatalf("issues = %+v", issues)
	}

	// Re-reporting updates the same user's note and merges into the open issue.
	rec = env.request(t, http.MethodPost, "/api/v1/songs/"+trackID+"/report",
		map[string]any{"note": "换了一版说明"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second report status=%d body=%s", rec.Code, rec.Body.String())
	}
	issues, err = env.store.ListSongIssues(t.Context(), store.SongIssueOpen, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || issues[0].ReportCount != 1 || issues[0].Reports[0].Note != "换了一版说明" {
		t.Fatalf("merged issues = %+v", issues)
	}

	if rec := env.request(t, http.MethodPost, "/api/v1/songs/so-missing/report",
		map[string]any{"note": "x"}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing song report status=%d body=%s", rec.Code, rec.Body.String())
	}
	bad := env.request(t, http.MethodPost, "/api/v1/songs/"+trackID+"/report",
		[]byte("{"), http.Header{"Content-Type": {"application/json"}})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("bad report status=%d body=%s", bad.Code, bad.Body.String())
	}
}

func TestDeleteTrackClearsListeningAndReports(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	trackID := "so-1"
	if err := env.store.SetStar(ctx, env.user.ID, "track", trackID, true); err != nil {
		t.Fatal(err)
	}
	if err := env.store.RecordPlay(ctx, env.user.ID, trackID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.RecordPlaybackEvent(ctx, env.user.ID, "e1", trackID, true, time.Now(), 1000); err != nil {
		t.Fatal(err)
	}
	rec := env.request(t, http.MethodPost, "/api/v1/songs/"+trackID+"/report",
		map[string]any{"note": "错误"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("report status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := env.store.DeleteTrack(ctx, trackID); err != nil {
		t.Fatal(err)
	}
	var events, annotations, issues int
	if err := env.store.DB().QueryRow(`select count(*) from playback_events where song_id = ?`, trackID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := env.store.DB().QueryRow(`select count(*) from annotation where item_type='track' and item_id = ?`, trackID).Scan(&annotations); err != nil {
		t.Fatal(err)
	}
	if err := env.store.DB().QueryRow(`select count(*) from song_issue where track_id = ?`, trackID).Scan(&issues); err != nil {
		t.Fatal(err)
	}
	if events != 0 || annotations != 0 || issues != 0 {
		t.Fatalf("after delete events=%d annotations=%d issues=%d", events, annotations, issues)
	}
}
