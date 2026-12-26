package lyric

import (
	"path/filepath"
	"testing"
)

func TestRematchProtectsExistingLyrics(t *testing.T) {
	ctx := t.Context()
	s, st, root, id := newTestService(t)
	setTrackMetadata(t, st, id, "七里香", 297)
	if err := s.ApplyText(ctx, id, "[00:02.00]old", "lrclib", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportSidecar(ctx, id, filepath.Join(root, "Artist/Album/01 Title.m4a")); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueRematch(ctx, id, false); err == nil {
		t.Fatal("listener can replace shared lyrics")
	}
	for range 2 {
		if err := s.QueueRematch(ctx, id, true); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.rematches) != 1 {
		t.Fatalf("queued %d times", len(s.rematches))
	}
	queued, previous, err := st.NextLyricRequest(ctx)
	if err != nil || queued != id || previous == nil {
		t.Fatalf("persisted request: %s %v", queued, err)
	}
	queuedTrack, err := st.Track(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	req := rematchRequest{*queuedTrack, previous}
	p := &countingProvider{name: "example"}
	s.providersOverride = []Provider{p}
	if _, err := s.rematch(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err := st.Lyric(ctx, id)
	if err != nil || got == nil || *got != *req.previous {
		t.Fatalf("miss changed lyrics: %+v %v", got, err)
	}
	p.results = []Result{{Source: "example", Title: "七里香", Artist: "周杰伦", Duration: 297, Synced: true, Content: "[00:01.00]new\n"}}
	if m, err := s.rematch(ctx, req); err != nil || m.Result != "matched" {
		t.Fatalf("%+v %v", m, err)
	}
	if got, err := st.Lyric(ctx, id); err != nil || got == nil || got.Source != "example" {
		t.Fatalf("replacement: %+v %v", got, err)
	}
	if err := s.ApplyText(ctx, id, "manual", SourceManual, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.rematch(ctx, req); err == nil {
		t.Fatal("ignored concurrent edit")
	}
	track, err := st.Track(ctx, id)
	if err != nil || CheckRematch(*track, true) == nil {
		t.Fatal("manual lyrics unprotected")
	}
}
