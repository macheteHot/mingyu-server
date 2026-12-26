package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSQLiteScrobbleTransaction(t *testing.T) {
	testScrobbleTransaction(t, newTestStore(t))
}

func testScrobbleTransaction(t *testing.T, s *Store) {
	ctx := t.Context()
	uid := "scrobble-" + time.Now().UTC().Format("20060102150405.000000000")
	t.Cleanup(func() { _, _ = s.DB().Exec(`delete from playback_events where user_id = ?`, uid) })
	at := time.Date(2024, 5, 1, 16, 1, 0, 0, time.UTC)
	play := func() (bool, error) {
		return s.RecordScrobbleV1(ctx, uid, "one", "so-1", true, at, 2500)
	}
	// The event has no user FK, but the annotation does. Failure must free the event ID.
	if dup, err := play(); dup || !errors.Is(err, ErrPlayAccounting) {
		t.Fatalf("missing user: duplicate=%v err=%v", dup, err)
	}
	if _, err := s.RecordScrobbleV1(ctx, uid, "two", "so-1", false, at, 500); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("partial play for deleted account: %v", err)
	}
	seedUser(t, s, uid, uid)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := play(); err != nil {
				t.Errorf("retry: %v", err)
			}
		}()
	}
	wg.Wait()
	if dup, err := play(); err != nil || !dup {
		t.Fatalf("repeat: duplicate=%v err=%v", dup, err)
	}
	if dup, err := s.RecordScrobbleV1(ctx, uid, "two", "so-1", false, at, 500); err != nil || dup {
		t.Fatalf("partial: duplicate=%v err=%v", dup, err)
	}
	ann, err := s.Annotations(ctx, uid, "track", []string{"so-1"})
	if err != nil || ann["so-1"].PlayCount != 1 {
		t.Fatalf("annotations: %+v err=%v", ann, err)
	}
	var plays int
	if err := s.DB().QueryRow(`select plays from dashboard_plays where day = ?`, "2024-05-02").Scan(&plays); err != nil || plays != 1 {
		t.Fatalf("daily plays=%d err=%v", plays, err)
	}
	days, err := s.PlaybackListenedByDay(ctx, uid, "", at, at.Add(time.Hour))
	if err != nil || len(days) != 1 || days[0] != (PlaybackListenDay{Day: "2024-05-02", Plays: 1, ListenedMs: 3000}) {
		t.Fatalf("listening days=%+v err=%v", days, err)
	}
}

func TestSQLitePlaybackEventsPersistAndDedup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	played := time.Date(2026, 12, 22, 3, 4, 5, 0, time.UTC)

	if _, err := st.RecordPlaybackEvent(ctx, "", "e1", "so-1", true, played, 0); err == nil ||
		!strings.Contains(err.Error(), "userID") {
		t.Fatalf("missing userID err = %v", err)
	}
	if _, err := st.RecordPlaybackEvent(ctx, "u1", "", "so-1", true, played, 0); err == nil ||
		!strings.Contains(err.Error(), "eventID") {
		t.Fatalf("missing eventID err = %v", err)
	}
	if _, err := st.RecordPlaybackEvent(ctx, "u1", "e1", "", true, played, 0); err == nil ||
		!strings.Contains(err.Error(), "songID") {
		t.Fatalf("missing songID err = %v", err)
	}

	dup, err := st.RecordPlaybackEvent(ctx, "u1", "e1", "so-1", true, played, 0)
	if err != nil || dup {
		t.Fatalf("first event dup=%v err=%v", dup, err)
	}
	dup, err = st.RecordPlaybackEvent(ctx, "u1", "e1", "so-2", false, played.Add(time.Hour), 0)
	if err != nil || !dup {
		t.Fatalf("duplicate event dup=%v err=%v", dup, err)
	}
	if _, err := st.RecordPlaybackEvent(ctx, "u2", "e1", "so-1", true, played, 0); err != nil {
		t.Fatalf("other user event: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Events survive reopening the SQLite file.
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n, err := st.CountPlaybackEvents(ctx, "u1")
	if err != nil || n != 1 {
		t.Fatalf("u1 events = %d, err = %v", n, err)
	}
	n, err = st.CountPlaybackEvents(ctx, "u2")
	if err != nil || n != 1 {
		t.Fatalf("u2 events = %d, err = %v", n, err)
	}
	if _, err := st.CountPlaybackEvents(ctx, ""); err == nil ||
		!strings.Contains(err.Error(), "userID") {
		t.Fatalf("count missing userID err = %v", err)
	}
}

func TestSQLitePlaybackEventsConcurrentWrites(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	now := time.Now().UTC()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			eventID := "ev-" + string(rune('a'+i))
			if _, err := st.RecordPlaybackEvent(ctx, "u1", eventID, "so-1", true, now, 1000); err != nil {
				t.Errorf("event %s: %v", eventID, err)
			}
		}(i)
	}
	wg.Wait()
	n, err := st.CountPlaybackEvents(ctx, "u1")
	if err != nil || n != 16 {
		t.Fatalf("events = %d, err = %v, want 16", n, err)
	}
}

func TestImportedPlaybackDayBoundaries(t *testing.T) {
	s := newTestStore(t)
	_, err := s.db.Exec(`insert into playback_events(user_id,event_id,song_id,completed,played_at,listened_ms) values
	('u','first','a',1,'2026-02-01T16:00:00.123Z',100),
	('u','last','a',1,'2026-02-02T15:59:59.999999Z',200),
	('u','next','a',1,'2026-02-02T16:00:00.123Z',400)`)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 2, 1, 16, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	days, err := s.PlaybackListenedByDay(t.Context(), "u", "", start, end)
	if err != nil || len(days) != 1 || days[0] != (PlaybackListenDay{Day: "2026-02-02", Plays: 2, ListenedMs: 300}) {
		t.Fatalf("days=%v err=%v", days, err)
	}
	if total, err := s.PlaybackListenedTotal(t.Context(), "u", "", start, end); err != nil || total != 300 {
		t.Fatalf("total=%d err=%v", total, err)
	}
}

func TestSQLitePlaybackListenedStats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	today := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)       // 10:00 Beijing
	yesterday := time.Date(2026, 12, 22, 15, 30, 0, 0, time.UTC) // 23:30 Beijing Dec 22

	events := []struct {
		eventID, songID string
		completed       bool
		playedAt        time.Time
		listenedMs      int64
	}{
		{"e1", "so-1", true, today, 30500},
		{"e2", "so-1", false, today.Add(time.Minute), 12000},
		{"e3", "so-2", true, yesterday, 20000},
	}
	for _, ev := range events {
		if dup, err := st.RecordPlaybackEvent(ctx, "u1", ev.eventID, ev.songID, ev.completed, ev.playedAt, ev.listenedMs); err != nil || dup {
			t.Fatalf("record %s dup=%v err=%v", ev.eventID, dup, err)
		}
	}
	// Duplicate event must not overwrite the original listened duration.
	if dup, err := st.RecordPlaybackEvent(ctx, "u1", "e1", "so-1", true, today, 99999); err != nil || !dup {
		t.Fatalf("duplicate record dup=%v err=%v", dup, err)
	}
	start := time.Date(2026, 12, 22, 0, 0, 0, 0, beijing).UTC()
	end := time.Date(2026, 12, 24, 0, 0, 0, 0, beijing).UTC()
	total, err := st.PlaybackListenedTotal(ctx, "u1", "", start, end)
	if err != nil || total != 62500 {
		t.Fatalf("total = %d, err = %v, want 62500", total, err)
	}
	dayStart := time.Date(2026, 12, 23, 0, 0, 0, 0, beijing).UTC()
	dayEnd := time.Date(2026, 12, 24, 0, 0, 0, 0, beijing).UTC()
	todayTotal, err := st.PlaybackListenedTotal(ctx, "u1", "", dayStart, dayEnd)
	if err != nil || todayTotal != 42500 {
		t.Fatalf("today total = %d, err = %v, want 42500", todayTotal, err)
	}
	days, err := st.PlaybackListenedByDay(ctx, "u1", "", start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 {
		t.Fatalf("days = %+v, want 2", days)
	}
	if days[0].Day != "2026-12-22" || days[0].ListenedMs != 20000 || days[0].Plays != 1 {
		t.Fatalf("day[0] = %+v", days[0])
	}
	if days[1].Day != "2026-12-23" || days[1].ListenedMs != 42500 || days[1].Plays != 1 {
		t.Fatalf("day[1] = %+v", days[1])
	}
	songTotal, err := st.PlaybackListenedTotal(ctx, "u1", "so-1", start, end)
	if err != nil || songTotal != 42500 {
		t.Fatalf("so-1 total = %d, err = %v, want 42500", songTotal, err)
	}
	songDays, err := st.PlaybackListenedByDay(ctx, "u1", "so-1", start, end)
	if err != nil || len(songDays) != 1 || songDays[0].Day != "2026-12-23" || songDays[0].Plays != 1 {
		t.Fatalf("so-1 days = %+v, err = %v", songDays, err)
	}
}
