package lyric

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// A provider that only has plain text must not be accepted as an upgrade.
func TestMatchSyncedSkipsPlainText(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "七里香", 297)

	svc.providersOverride = []Provider{&countingProvider{name: "lrclib", results: []Result{{
		Source: "lrclib", Title: "七里香", Artist: "周杰伦", Duration: 297,
		Content: "plain only\n", Synced: false,
	}}}}
	if got, err := svc.MatchSynced(ctx, track); err != nil || got != nil {
		t.Fatalf("plain text accepted: %+v, %v", got, err)
	}

	svc.providersOverride = []Provider{&countingProvider{name: "example", results: []Result{{
		Source: "example", Title: "七里香", Artist: "周杰伦", Duration: 297,
		Content: "[00:01.00]synced\n", Synced: true,
	}}}}
	got, err := svc.MatchSynced(ctx, track)
	if err != nil || got == nil || !got.Synced {
		t.Fatalf("synced match = %+v, %v", got, err)
	}
}

// The refetch job replaces only the tracks a provider has timestamps for; the
// others keep their plain text.
func TestSyncedRefetchReplacesOnlyWithTimestamps(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	setTrackMetadata(t, st, id, "七里香", 297)
	keptID := addTrack(t, st, root, "so-kept", "晴天", 269, "Artist/Album/02 晴天.m4a")

	if err := svc.ApplyText(ctx, id, "第一行\n第二行\n", SourceFile, ""); err != nil {
		t.Fatalf("seed lyric: %v", err)
	}
	if err := svc.ApplyText(ctx, keptID, "只有文字\n", SourceFile, ""); err != nil {
		t.Fatalf("seed lyric: %v", err)
	}

	svc.providersOverride = []Provider{funcProvider{f: func(q Query) ([]Result, error) {
		if q.Title != "七里香" {
			return []Result{{
				Source: "lrclib", Title: q.Title, Artist: q.Artist, Duration: q.Duration,
				Content: "another plain text\n", Synced: false,
			}}, nil
		}
		return []Result{{
			Source: "example", Title: "七里香", Artist: "周杰伦", Duration: 297,
			Content: "[00:01.00]第一行\n[00:03.00]第二行\n", Synced: true, Local: true,
		}}, nil
	}}}

	svc.runSyncedRefetch(ctx)

	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil || !stored.Synced || stored.Source != "example" {
		t.Fatalf("upgraded lyric = %+v, %v", stored, err)
	}
	kept, err := st.Lyric(ctx, keptID)
	if err != nil || kept == nil || kept.Synced || kept.Content != "只有文字\n" {
		t.Fatalf("plain lyric changed = %+v, %v", kept, err)
	}
	if track, _ := st.Track(ctx, id); track.LyricState != store.LyricDone {
		t.Fatalf("state after upgrade = %q", track.LyricState)
	}

	stats := svc.Status()
	if stats.Scanned != 2 || stats.Replaced != 1 || stats.Kept != 1 || stats.Found != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

// The match dialog ranks a duration match first and, among equally close
// candidates, a lyric that carries timestamps.
func TestSearchPrefersDurationThenTimestamps(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := newTestService(t)
	svc.providersOverride = []Provider{fakeProvider{results: []Result{
		{Source: "lrclib", RemoteID: "plain-close", Title: "七里香", Artist: "周杰伦",
			Duration: 120, Content: "plain\n", Synced: false},
		{Source: "example", RemoteID: "synced-close", Title: "七里香", Artist: "周杰伦",
			Duration: 100, Content: "[00:01.00]line\n", Synced: true},
		{Source: "lrclib", RemoteID: "plain-exact", Title: "七里香", Artist: "周杰伦",
			Duration: 100, Content: "plain\n", Synced: false},
		{Source: "example", RemoteID: "synced-far", Title: "七里香", Artist: "周杰伦",
			Duration: 130, Content: "[00:01.00]line\n", Synced: true},
	}}}

	items, err := svc.Search(ctx, Query{Title: "七里香", Artist: "周杰伦", Duration: 100}, 8)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("items = %d, want 4", len(items))
	}
	want := []string{"synced-close", "plain-exact", "synced-far", "plain-close"}
	for i, id := range want {
		if items[i].RemoteID != id {
			got := make([]string, len(items))
			for j, item := range items {
				got[j] = item.RemoteID
			}
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestShiftKeepsSourceAndWritesSidecar(t *testing.T) {
	ctx := context.Background()
	svc, _, root, id := newTestService(t)
	content := "[00:01.00]a\n[00:02.50]b\n"
	if err := svc.ApplyText(ctx, id, content, "example", "42"); err != nil {
		t.Fatalf("apply: %v", err)
	}

	got, err := svc.Shift(ctx, id, -1000)
	if err != nil || got == nil {
		t.Fatalf("shift = %+v, %v", got, err)
	}
	if got.Content != "[offset:-1000]\n[00:01.00]a\n[00:02.50]b\n" || got.Source != "example" || !got.Synced {
		t.Fatalf("shifted = %+v", got)
	}
	if lyricOffset := OffsetMs(got.Content); lyricOffset != -1000 {
		t.Fatalf("offset = %d, want -1000", lyricOffset)
	}
	sidecar, err := os.ReadFile(filepath.Join(root, "Artist", "Album", "01 Title.lrc"))
	if err != nil || string(sidecar) != got.Content {
		t.Fatalf("sidecar = %q, %v", sidecar, err)
	}

	// A second offset accumulates in the metadata instead of moving lines.
	got, err = svc.Shift(ctx, id, 250)
	if err != nil || got == nil {
		t.Fatalf("second shift = %+v, %v", got, err)
	}
	if got.Content != "[offset:-750]\n[00:01.00]a\n[00:02.50]b\n" || OffsetMs(got.Content) != -750 {
		t.Fatalf("accumulated = %+v", got)
	}

	// Plain text has no timestamps to move.
	if err := svc.ApplyText(ctx, id, "plain\n", SourceFile, ""); err != nil {
		t.Fatalf("apply plain: %v", err)
	}
	if _, err := svc.Shift(ctx, id, 100); err == nil {
		t.Fatal("plain lyric shift accepted")
	}
}
