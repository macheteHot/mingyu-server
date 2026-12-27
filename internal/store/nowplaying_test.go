package store

import (
	"testing"
	"time"
)

func TestSQLiteNowPlayingSessionsIsolated(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	seedUser(t, s, "u1", "alice")
	seedAlbum(t, s, "al-np", "ar-np", "Album")
	libID := seedLibrary(t, s)
	for _, id := range []string{"so-1", "so-2"} {
		seedTrack(t, s, Track{
			ID: id, LibraryID: int(libID), ArtistID: "ar-ar-np", AlbumID: "al-np",
			Title: "Song " + id, SortTitle: "Song " + id, Duration: 200,
			FilePath: id + ".flac", Size: 1, DownloadState: "done",
		})
	}

	// Legacy client without sessionId uses the default session.
	if err := s.SetNowPlaying(ctx, "u1", "", "so-1", "playing", 1000, 1, "api-v1"); err != nil {
		t.Fatal(err)
	}
	// Concurrent iOS session reports another song.
	if err := s.SetNowPlaying(ctx, "u1", "ios-1", "so-2", "playing", 2000, 1, "ios"); err != nil {
		t.Fatal(err)
	}
	states, err := s.NowPlaying(ctx)
	if err != nil || len(states) != 2 {
		t.Fatalf("NowPlaying = %+v, err=%v", states, err)
	}
	bySession := map[string]NowPlayingState{}
	for _, st := range states {
		bySession[st.SessionID] = st
	}
	if got := bySession["default"]; got.MediaID != "so-1" || got.Client != "api-v1" || got.State != "playing" {
		t.Fatalf("default session = %+v", got)
	}
	if got := bySession["ios-1"]; got.MediaID != "so-2" || got.Client != "ios" || got.State != "playing" {
		t.Fatalf("ios session = %+v", got)
	}

	// LiveTracks counts and projects both sessions of the requested user.
	active, cards, err := s.LiveTracks(ctx, time.Now(), "u1")
	if err != nil || active != 2 || len(cards) != 2 {
		t.Fatalf("LiveTracks active=%d cards=%+v err=%v", active, cards, err)
	}
	seenClient := map[string]bool{}
	for _, card := range cards {
		seenClient[card.Client+"|"+card.SessionID] = true
	}
	if !seenClient["api-v1|default"] || !seenClient["ios|ios-1"] {
		t.Fatalf("LiveTracks clients = %+v", seenClient)
	}

	// Pausing one session must not hide the other playing session.
	if err := s.SetNowPlaying(ctx, "u1", "ios-1", "so-2", "paused", 2500, 1, "ios"); err != nil {
		t.Fatal(err)
	}
	active, cards, err = s.LiveTracks(ctx, time.Now(), "u1")
	if err != nil || active != 1 || len(cards) != 1 || cards[0].SessionID != "default" {
		t.Fatalf("after pause active=%d cards=%+v err=%v", active, cards, err)
	}

	// Stopping one session deletes only that session.
	if err := s.SetNowPlaying(ctx, "u1", "ios-1", "", "stopped", 0, 1, "ios"); err != nil {
		t.Fatal(err)
	}
	states, _ = s.NowPlaying(ctx)
	if len(states) != 1 || states[0].SessionID != "default" {
		t.Fatalf("after stop = %+v", states)
	}

	// ClearNowPlaying is session-scoped.
	if err := s.ClearNowPlaying(ctx, "u1", "other", ""); err != nil {
		t.Fatal(err)
	}
	if states, _ := s.NowPlaying(ctx); len(states) != 1 {
		t.Fatalf("wrong session clear removed row: %+v", states)
	}
	if err := s.ClearNowPlaying(ctx, "u1", "default", "so-1"); err != nil {
		t.Fatal(err)
	}
	if states, _ := s.NowPlaying(ctx); len(states) != 0 {
		t.Fatalf("default session clear left rows: %+v", states)
	}
}

func TestSQLiteNowPlayingTargetAndCleanup(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	seedUser(t, s, "u1", "alice")
	if err := s.SetNowPlaying(ctx, "u1", "paused-new", "so-2", "paused", 0, 1, "web"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNowPlaying(ctx, "u1", "playing-old", "so-1", "playing", 0, 1, "ios"); err != nil {
		t.Fatal(err)
	}
	// Make the paused session newer; PlaybackTarget still prefers playing.
	if _, err := s.DB().Exec(`update now_playing set updated_ms = ? where user_id = 'u1' and session_id = 'paused-new'`, nowMillis()+1000); err != nil {
		t.Fatal(err)
	}
	if id, err := s.PlaybackTarget(ctx, "u1"); err != nil || id != "so-1" {
		t.Fatalf("PlaybackTarget = %q, err=%v, want so-1", id, err)
	}

	// Stale sessions (>24h) are pruned on the next write for that user.
	if _, err := s.DB().Exec(`update now_playing set updated_ms = ? where user_id = 'u1' and session_id = 'playing-old'`,
		nowMillis()-nowPlayingRetentionMs-1000); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNowPlaying(ctx, "u1", "fresh", "so-3", "playing", 0, 1, "mac"); err != nil {
		t.Fatal(err)
	}
	states, _ := s.NowPlaying(ctx)
	for _, st := range states {
		if st.SessionID == "playing-old" {
			t.Fatalf("stale session survived cleanup: %+v", states)
		}
	}
}

func TestIsPlayingMedia(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	seedUser(t, st, "u1", "alice")
	if err := st.SetNowPlaying(ctx, "u1", "s1", "so-p-1", "playing", 1000, 1, "web"); err != nil {
		t.Fatal(err)
	}
	if !st.IsPlayingMedia(ctx, "u1", "so-p-1") || !st.IsPlayingMedia(ctx, "", "so-p-1") {
		t.Fatal("active playing session not detected")
	}
	if st.IsPlayingMedia(ctx, "u2", "so-p-1") || st.IsPlayingMedia(ctx, "u1", "so-p-other") {
		t.Fatal("unexpected playing match")
	}
	if err := st.SetNowPlaying(ctx, "u1", "s1", "so-p-1", "paused", 1000, 1, "web"); err != nil {
		t.Fatal(err)
	}
	if st.IsPlayingMedia(ctx, "u1", "so-p-1") {
		t.Fatal("paused session counted as playing")
	}
}
