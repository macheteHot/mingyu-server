package store

import (
	"context"
	"testing"
)

func TestPendingLyricsWaitsForCleanup(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)

	add := func(id, origin string, locked bool, state string) {
		track := Track{
			ID: id, LibraryID: int(lib), Title: id, SortTitle: id, Duration: 100,
			Suffix: "m4a", ContentType: "audio/mp4", FilePath: id + ".m4a",
			OriginType: origin, DownloadState: "done",
		}
		if origin != "" {
			// The partial unique index covers (origin_type, origin_id), so the id
			// must be unique per source too.
			track.OriginID = id
		}
		seedUnlockedTrack(t, st, track)
		if locked {
			if err := st.SetTrackLocked(ctx, id, true); err != nil {
				t.Fatalf("lock %s: %v", id, err)
			}
		}
		if state != LyricNone {
			if err := st.SetLyricState(ctx, id, state, ""); err != nil {
				t.Fatalf("state %s: %v", id, err)
			}
		}
	}

	add("so-ex-raw", "example", false, LyricNone)    // not cleaned: must wait
	add("so-ex-clean", "example", true, LyricNone)   // cleaned: eligible
	add("so-local", "", false, LyricNone)            // unscraped local file: must wait
	add("so-ot", "other", false, LyricNone)          // not cleaned: must wait
	add("so-done", "example", true, LyricDone)       // already has lyrics
	add("so-missing", "example", true, LyricMissing) // looked up, not found
	add("so-pending", "", false, LyricPending)       // queued by a download, not cleaned yet

	tracks, err := st.PendingLyrics(ctx, 20)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	got := map[string]bool{}
	for _, tr := range tracks {
		got[tr.ID] = true
	}
	for _, id := range []string{"so-ex-clean"} {
		if !got[id] {
			t.Errorf("%s should be eligible", id)
		}
	}
	for _, id := range []string{"so-ex-raw", "so-local", "so-ot", "so-done", "so-missing", "so-pending"} {
		if got[id] {
			t.Errorf("%s must not be eligible", id)
		}
	}
}

func TestSaveAndClearLyric(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedTrack(t, st, Track{
		ID: "so-1", LibraryID: int(lib), Title: "T", SortTitle: "T", Duration: 60,
		Suffix: "m4a", ContentType: "audio/mp4", FilePath: "T.m4a", DownloadState: "done",
	})

	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "so-1", Source: "lrclib", RemoteID: "9",
		Synced: true, Content: "[00:01.00]a\n", TranslationState: "none",
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := st.Lyric(ctx, "so-1")
	if err != nil || got == nil {
		t.Fatalf("lyric = %v, %v", got, err)
	}
	if got.Source != "lrclib" || !got.Synced || got.RemoteID != "9" {
		t.Fatalf("lyric = %+v", got)
	}
	if got.TranslationState != "none" {
		t.Fatalf("translation state = %q, want none", got.TranslationState)
	}
	track, err := st.Track(ctx, "so-1")
	if err != nil || track.LyricState != LyricDone || track.LyricSource != "lrclib" {
		t.Fatalf("track = %+v, %v", track, err)
	}

	counts, err := st.LyricCounts(ctx)
	if err != nil || counts[LyricDone] != 1 {
		t.Fatalf("counts = %v, %v", counts, err)
	}

	if err := st.ClearLyric(ctx, "so-1"); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, _ := st.Lyric(ctx, "so-1"); got != nil {
		t.Fatalf("lyric survived clear: %+v", got)
	}
	if track, _ := st.Track(ctx, "so-1"); track.LyricState != LyricNone {
		t.Fatalf("state after clear = %q", track.LyricState)
	}

	// The admin list filters by state and free-text query.
	if _, total, err := st.LyricTracks(ctx, LyricFilter{Query: "T", State: LyricNone, Limit: 10}); err != nil || total != 1 {
		t.Fatalf("LyricTracks = %d, %v", total, err)
	}
	if _, total, err := st.LyricTracks(ctx, LyricFilter{State: LyricDone, Limit: 10}); err != nil || total != 0 {
		t.Fatalf("LyricTracks(done) = %d, %v", total, err)
	}

	// After the clear the track has no lyrics and no translation row, so the
	// "no lyrics" filter finds it and the translation filters find nothing.
	if _, total, err := st.LyricTracks(ctx, LyricFilter{HasLyrics: "no", Limit: 10}); err != nil || total != 1 {
		t.Fatalf("LyricTracks(no lyrics) = %d, %v", total, err)
	}
	if _, total, err := st.LyricTracks(ctx, LyricFilter{HasLyrics: "yes", Limit: 10}); err != nil || total != 0 {
		t.Fatalf("LyricTracks(has lyrics after clear) = %d, %v", total, err)
	}
	if _, total, err := st.LyricTracks(ctx, LyricFilter{Translation: "none", Limit: 10}); err != nil || total != 0 {
		t.Fatalf("LyricTracks(translation none after clear) = %d, %v", total, err)
	}

	// A saved lyric is filterable by its translation state.
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "so-1", Source: "lrclib", Synced: true,
		Content: "[00:01.00]a\n", TranslationState: "pending",
	}); err != nil {
		t.Fatalf("save again: %v", err)
	}
	if _, total, err := st.LyricTracks(ctx, LyricFilter{Translation: "pending", Limit: 10}); err != nil || total != 1 {
		t.Fatalf("LyricTracks(pending translation) = %d, %v", total, err)
	}
	if _, total, err := st.LyricTracks(ctx, LyricFilter{HasLyrics: "yes", Limit: 10}); err != nil || total != 1 {
		t.Fatalf("LyricTracks(has lyrics) = %d, %v", total, err)
	}
}

func TestPendingLyricsPrioritisesNewest(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)

	add := func(id, origin, state, created string) {
		seedTrack(t, st, Track{
			ID: id, LibraryID: int(lib), Title: id, SortTitle: id, Duration: 100,
			Suffix: "m4a", ContentType: "audio/mp4", FilePath: id + ".m4a",
			OriginType: origin, DownloadState: "done",
		})
		if _, err := st.DB().Exec(`update track set created_at = ? where id = ?`, created, id); err != nil {
			t.Fatalf("created_at %s: %v", id, err)
		}
		if state != LyricNone {
			if err := st.SetLyricState(ctx, id, state, ""); err != nil {
				t.Fatalf("state %s: %v", id, err)
			}
		}
	}

	add("old", "", LyricNone, "2026-01-01T00:00:00Z")
	add("new", "", LyricNone, "2026-12-01T00:00:00Z")
	add("queued", "example", LyricPending, "2026-02-01T00:00:00Z")
	if err := st.SetTrackLocked(ctx, "queued", true); err != nil {
		t.Fatalf("lock: %v", err)
	}

	tracks, err := st.PendingLyrics(ctx, 10)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	got := make([]string, 0, len(tracks))
	for _, track := range tracks {
		got = append(got, track.ID)
	}
	want := []string{"queued", "new", "old"}
	if len(got) != len(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestLyricMatchHistory(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	if err := st.RecordLyricMatch(ctx, LyricMatch{
		TrackID: "so-1", Title: "歌", Artist: "人", Provider: "lrclib-local",
		Local: true, Source: "lrclib", RemoteID: "9", Result: "matched", DurationDiff: 1,
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := st.RecordLyricMatch(ctx, LyricMatch{
		TrackID: "so-2", Title: "另一首", Result: "missing", Detail: "no result",
	}); err != nil {
		t.Fatalf("record 2: %v", err)
	}
	got, err := st.LyricMatches(ctx, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("matches = %+v, %v", got, err)
	}
	if got[0].TrackID != "so-2" || got[0].Result != "missing" {
		t.Fatalf("newest first = %+v", got[0])
	}
	if !got[1].Local || got[1].Provider != "lrclib-local" || got[1].DurationDiff != 1 {
		t.Fatalf("first record = %+v", got[1])
	}
}

func TestResetMissingLyrics(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedTrack(t, st, Track{ID: "retry", LibraryID: int(lib), Title: "Retry", FilePath: "retry.m4a", DownloadState: "done"})
	if err := st.SetLyricState(ctx, "retry", LyricMissing, "lrclib"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLyricLocal(ctx, "retry", "miss"); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ResetMissingLyrics(ctx); err != nil || n != 1 {
		t.Fatalf("reset = %d, %v", n, err)
	}
	local, err := st.LocalPendingLyrics(ctx, 1)
	if err != nil || len(local) != 1 || local[0].LyricState != LyricPending || local[0].LyricSource != "" {
		t.Fatalf("local retry = %+v, %v", local, err)
	}

	// A retry may arrive after another worker has completed the lookup.
	if err := st.SetLyricState(ctx, "retry", LyricDone, "file"); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkLyricPending(ctx, "retry"); err != nil {
		t.Fatal(err)
	}
	if state, err := st.TrackState(ctx, "retry"); err != nil || state.LyricState != LyricDone {
		t.Fatalf("completed track after retry = %+v, %v", state, err)
	}
}

func TestLyricLanes(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	add := func(id string, state, local string) {
		seedTrack(t, st, Track{
			ID: id, LibraryID: int(lib), Title: id, SortTitle: id, Duration: 100,
			Suffix: "m4a", ContentType: "audio/mp4", FilePath: id + ".m4a", DownloadState: "done",
		})
		if state != LyricNone {
			if err := st.SetLyricState(ctx, id, state, ""); err != nil {
				t.Fatalf("state: %v", err)
			}
		}
		if local != "" {
			if err := st.SetLyricLocal(ctx, id, local); err != nil {
				t.Fatalf("local: %v", err)
			}
		}
	}
	add("unchecked", LyricNone, "")
	add("local-miss", LyricNone, "miss")
	add("online-wait", LyricPending, "miss")
	add("done", LyricDone, "hit")
	add("missing", LyricMissing, "miss")

	local, err := st.LocalPendingLyrics(ctx, 10)
	if err != nil || len(local) != 1 || local[0].ID != "unchecked" {
		t.Fatalf("local lane = %+v, %v", local, err)
	}
	online, err := st.OnlinePendingLyrics(ctx, 10)
	if err != nil {
		t.Fatalf("online lane: %v", err)
	}
	got := map[string]bool{}
	for _, tr := range online {
		got[tr.ID] = true
	}
	if !got["local-miss"] || !got["online-wait"] || len(got) != 2 {
		t.Fatalf("online lane = %+v", online)
	}
}

func TestUnsyncedLyrics(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	for _, id := range []string{"so-plain", "so-synced", "so-none"} {
		seedTrack(t, st, Track{
			ID: id, LibraryID: int(lib), Title: id, SortTitle: id, Duration: 100,
			Suffix: "m4a", ContentType: "audio/mp4", FilePath: id + ".m4a", DownloadState: "done",
		})
	}
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "so-plain", Source: "file", Content: "plain text\n", TranslationState: "none",
	}); err != nil {
		t.Fatalf("save plain: %v", err)
	}
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "so-synced", Source: "lrclib", Synced: true,
		Content: "[00:01.00]line\n", TranslationState: "none",
	}); err != nil {
		t.Fatalf("save synced: %v", err)
	}

	tracks, err := st.UnsyncedLyrics(ctx, 10)
	if err != nil || len(tracks) != 1 || tracks[0].ID != "so-plain" {
		t.Fatalf("unsynced = %+v, %v", tracks, err)
	}
	if n, err := st.CountUnsyncedLyrics(ctx); err != nil || n != 1 {
		t.Fatalf("count = %d, %v", n, err)
	}

	// The admin list can be narrowed to either side of the timestamps.
	if _, total, err := st.LyricTracks(ctx, LyricFilter{Synced: "no", Limit: 10}); err != nil || total != 1 {
		t.Fatalf("LyricTracks(synced no) = %d, %v", total, err)
	}
	if _, total, err := st.LyricTracks(ctx, LyricFilter{Synced: "yes", Limit: 10}); err != nil || total != 1 {
		t.Fatalf("LyricTracks(synced yes) = %d, %v", total, err)
	}
}
