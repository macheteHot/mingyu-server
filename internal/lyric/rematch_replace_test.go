package lyric

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func setTrackDuration(t *testing.T, st *store.Store, id string, duration float64) {
	t.Helper()
	if _, err := st.DB().Exec(`update track set duration = ? where id = ?`, duration, id); err != nil {
		t.Fatal(err)
	}
}

func TestDurationChangedEnough(t *testing.T) {
	cases := []struct {
		old, new float64
		want     bool
	}{
		{180, 180, false},
		{180, 181, false},
		{180, 200, true},
		{0, 180, true},
		{180, 0, true},
		{0, 0, false},
	}
	for _, tc := range cases {
		if got := DurationChangedEnough(tc.old, tc.new); got != tc.want {
			t.Errorf("DurationChangedEnough(%v, %v) = %v, want %v", tc.old, tc.new, got, tc.want)
		}
	}
}

func TestRebuildAfterReplaceKeepsOrdinaryLyricAndClearsOffsets(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	user := highPrecisionAdmin(t, st)

	if err := svc.ApplyText(ctx, id, "[00:01.00]source line", "lrclib", "1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if _, err := svc.SetUserOffset(ctx, id, user.ID, 400); err != nil {
		t.Fatalf("set offset: %v", err)
	}
	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	if data, err := os.ReadFile(sidecar); err != nil || !strings.Contains(string(data), "[offset:+400]") {
		t.Fatalf("sidecar before replace = %q, %v", data, err)
	}

	rebuilt, err := svc.RebuildAfterReplace(ctx, id)
	if err != nil || !rebuilt {
		t.Fatalf("rebuild = %v, %v; want true", rebuilt, err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("ordinary lyric lost: %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginScraped || stored.Source != "lrclib" ||
		!strings.Contains(stored.Content, "source line") || OffsetMs(stored.Content) != 0 {
		t.Fatalf("lyric after replace = %+v", stored)
	}
	offsets, err := st.LyricOffsets(ctx, id)
	if err != nil || len(offsets) != 0 {
		t.Fatalf("offsets after replace = %+v, %v", offsets, err)
	}
	track, err := st.Track(ctx, id)
	if err != nil || track.LyricState != store.LyricDone {
		t.Fatalf("track lyric state = %+v, %v", track, err)
	}
	if data, err := os.ReadFile(sidecar); err != nil || strings.Contains(string(data), "[offset") ||
		!strings.Contains(string(data), "source line") {
		t.Fatalf("sidecar after replace = %q, %v", data, err)
	}
}

func TestRebuildAfterReplaceInvalidatesManualAndRestoresOrdinary(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	user := highPrecisionAdmin(t, st)

	if err := svc.ApplyText(ctx, id, "[00:01.00]source line", "lrclib", "1"); err != nil {
		t.Fatalf("apply source: %v", err)
	}
	if err := svc.ApplyManual(ctx, id, "[00:01.00]manual line", "admin"); err != nil {
		t.Fatalf("apply manual: %v", err)
	}
	if _, err := svc.SetUserOffset(ctx, id, user.ID, -300); err != nil {
		t.Fatalf("set offset: %v", err)
	}
	rebuilt, err := svc.RebuildAfterReplace(ctx, id)
	if err != nil || !rebuilt {
		t.Fatalf("rebuild = %v, %v; want true", rebuilt, err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("lyric after replace = %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginScraped || stored.Source != "lrclib" ||
		!strings.Contains(stored.Content, "source line") || strings.Contains(stored.Content, "manual line") ||
		stored.ManualBy != "" || stored.ManualAt != "" || OffsetMs(stored.Content) != 0 {
		t.Fatalf("lyric was not reset to ordinary source lyric: %+v", stored)
	}
	if hist, _ := st.LyricHistory(ctx, id, 20); len(hist) != 0 {
		t.Fatalf("old lyric history survived: %+v", hist)
	}
	if data, err := os.ReadFile(filepath.Join(root, "Artist", "Album", "01 Title.lrc")); err != nil ||
		!strings.Contains(string(data), "source line") || strings.Contains(string(data), "manual line") {
		t.Fatalf("sidecar after reset = %q, %v", data, err)
	}
	// High-precision generation is allowed again even though the old lyric was manual.
	out, err := st.RequestHighPrecisionLyric(ctx, user.ID, id, stored.Version)
	if err != nil || out.TaskID == "" || out.Outcome == "rejected_manual" {
		t.Fatalf("high precision request after reset = %+v, %v", out, err)
	}
}

func TestRebuildAfterReplaceInvalidatesActiveGenerationTask(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	user := highPrecisionAdmin(t, st)

	if err := svc.ApplyText(ctx, id, "[00:01.00]source line", "lrclib", "1"); err != nil {
		t.Fatalf("apply source: %v", err)
	}
	first, err := st.AdminQueueHighPrecision(ctx, user.ID, id)
	if err != nil || first.TaskID == "" {
		t.Fatalf("queue first = %+v, %v", first, err)
	}
	rebuilt, err := svc.RebuildAfterReplace(ctx, id)
	if err != nil || !rebuilt {
		t.Fatalf("rebuild = %v, %v; want true", rebuilt, err)
	}
	task, err := st.LyricGenerationTask(ctx, first.TaskID)
	if err != nil || task.Status != store.LyricTaskSuperseded {
		t.Fatalf("old task = %+v, %v; want superseded", task, err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("lyric after rebuild = %v, %v", stored, err)
	}
	second, err := st.RequestHighPrecisionLyric(ctx, user.ID, id, stored.Version)
	if err != nil || second.TaskID == "" || second.TaskID == first.TaskID {
		t.Fatalf("new high precision request = %+v, %v", second, err)
	}
}

func TestRebuildAfterReplaceUsesSourcePluginLyric(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	if err := svc.ApplyManual(ctx, id, "[00:01.00]manual line", "admin"); err != nil {
		t.Fatalf("apply manual: %v", err)
	}
	if _, err := st.DB().Exec(`update track set origin_type = 'example', origin_id = 'vid-1' where id = ?`, id); err != nil {
		t.Fatal(err)
	}
	var gotOrigin, gotID string
	svc.sourceLyrics = func(_ context.Context, originType, originID, songID string) (string, error) {
		gotOrigin, gotID = originType, originID
		return "[00:01.00]from source plugin\n", nil
	}
	rebuilt, err := svc.RebuildAfterReplace(ctx, id)
	if err != nil || !rebuilt {
		t.Fatalf("rebuild = %v, %v; want true", rebuilt, err)
	}
	if gotOrigin != "example" || gotID != "vid-1" {
		t.Fatalf("source lyric args = %q %q", gotOrigin, gotID)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("lyric after rebuild = %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginScraped || stored.Source != "example" ||
		stored.RemoteID != "vid-1" || !strings.Contains(stored.Content, "from source plugin") ||
		strings.Contains(stored.Content, "manual line") {
		t.Fatalf("source lyric was not written as ordinary lyric: %+v", stored)
	}
	if data, err := os.ReadFile(filepath.Join(root, "Artist", "Album", "01 Title.lrc")); err != nil ||
		!strings.Contains(string(data), "from source plugin") {
		t.Fatalf("sidecar = %q, %v", data, err)
	}
}

func TestRebuildAfterReplaceWithoutOrdinaryLyricQueues(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	user := highPrecisionAdmin(t, st)
	if err := svc.ApplyManual(ctx, id, "[00:01.00]manual only", "admin"); err != nil {
		t.Fatalf("apply manual: %v", err)
	}
	rebuilt, err := svc.RebuildAfterReplace(ctx, id)
	if err != nil || !rebuilt {
		t.Fatalf("rebuild = %v, %v; want true", rebuilt, err)
	}
	if stored, err := st.Lyric(ctx, id); err != nil || stored != nil {
		t.Fatalf("manual lyric survived without ordinary fallback: %v, %v", stored, err)
	}
	track, err := st.Track(ctx, id)
	if err != nil || track.LyricState != store.LyricPending {
		t.Fatalf("track state = %+v, %v; want pending", track, err)
	}
	out, err := st.RequestHighPrecisionLyric(ctx, user.ID, id, "")
	if err != nil || out.TaskID == "" || out.Outcome == "rejected_manual" {
		t.Fatalf("high precision request after reset = %+v, %v", out, err)
	}
}
