package store

import (
	"context"
	"testing"
	"time"
)

func TestRecordPlayV1DashboardAndRepeat(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	seedUser(t, s, "u1", "alice")

	at := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	if err := s.RecordPlayV1(ctx, "u1", "so-1", at); err != nil {
		t.Fatalf("RecordPlayV1: %v", err)
	}
	if err := s.RecordPlayV1(ctx, "u1", "so-1", at.Add(10*time.Minute)); err != nil {
		t.Fatalf("RecordPlayV1 second: %v", err)
	}
	ann, err := s.Annotations(ctx, "u1", "track", []string{"so-1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ann["so-1"]; got.PlayCount != 2 || got.LastPlayedAt != at.Add(10*time.Minute).Format(time.RFC3339) {
		t.Fatalf("annotation = %+v, want play_count=2 last_played_at=%s", got, at.Add(10*time.Minute).Format(time.RFC3339))
	}
	var plays int
	if err := s.DB().QueryRow(`select plays from dashboard_plays where day = ?`, BeijingDay(at)).Scan(&plays); err != nil {
		t.Fatalf("dashboard plays: %v", err)
	}
	if plays != 2 {
		t.Fatalf("dashboard plays = %d, want 2", plays)
	}
}
