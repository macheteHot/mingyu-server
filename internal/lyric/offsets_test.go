package lyric

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestConsensusOffsetMedian(t *testing.T) {
	votes := func(values ...int64) []store.LyricOffset {
		out := make([]store.LyricOffset, len(values))
		for i, v := range values {
			out[i] = store.LyricOffset{OffsetMs: v}
		}
		return out
	}
	if got := ConsensusOffset(nil); got != 0 {
		t.Fatalf("empty consensus = %d, want 0", got)
	}
	if got := ConsensusOffset(votes(500)); got != 500 {
		t.Fatalf("single vote = %d, want 500", got)
	}
	if got := ConsensusOffset(votes(500, 400)); got != 450 {
		t.Fatalf("two votes = %d, want 450", got)
	}
	if got := ConsensusOffset(votes(0, 100, 10000)); got != 100 {
		t.Fatalf("three votes = %d, want 100", got)
	}
	if got := ConsensusOffset(votes(0, 100, 200, 10000, 100000)); got != 200 {
		t.Fatalf("five votes = %d, want 200", got)
	}
}

func TestUserOffsetVotesAndConsensus(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	if err := svc.ApplyText(ctx, id, "[00:01.00]a\n[00:02.50]b\n", "example", "42"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	userA, err := st.EnsureDevUser(ctx, "user-a")
	if err != nil {
		t.Fatalf("create user A: %v", err)
	}
	userB, err := st.EnsureDevUser(ctx, "user-b")
	if err != nil {
		t.Fatalf("create user B: %v", err)
	}
	userC, err := st.EnsureDevUser(ctx, "user-c")
	if err != nil {
		t.Fatalf("create user C: %v", err)
	}

	// User A votes +500; as the only vote it becomes the shared offset.
	l, err := svc.SetUserOffset(ctx, id, userA.ID, 500)
	if err != nil {
		t.Fatalf("A vote: %v", err)
	}
	if got := OffsetMs(l.Content); got != 500 || !l.Synced {
		t.Fatalf("after A: offset=%d lyric=%+v", got, l.Content)
	}
	if got, err := svc.EffectiveOffset(ctx, id, userA.ID); err != nil || got != 500 {
		t.Fatalf("A effective = %d, %v", got, err)
	}
	if got, err := svc.EffectiveOffset(ctx, id, userB.ID); err != nil || got != 500 {
		t.Fatalf("B follows global = %d, %v", got, err)
	}

	// User B votes +400: A keeps their own vote, B keeps theirs, and the shared
	// consensus becomes their midpoint.
	l, err = svc.SetUserOffset(ctx, id, userB.ID, 400)
	if err != nil {
		t.Fatalf("B vote: %v", err)
	}
	if got := OffsetMs(l.Content); got != 450 {
		t.Fatalf("consensus = %d, want 450", got)
	}
	if got, _ := svc.EffectiveOffset(ctx, id, userA.ID); got != 500 {
		t.Fatalf("A effective = %d, want 500", got)
	}
	if got, _ := svc.EffectiveOffset(ctx, id, userB.ID); got != 400 {
		t.Fatalf("B effective = %d, want 400", got)
	}
	if got, _ := svc.EffectiveOffset(ctx, id, userC.ID); got != 450 {
		t.Fatalf("C effective = %d, want 450", got)
	}
	sidecar, err := os.ReadFile(filepath.Join(root, "Artist", "Album", "01 Title.lrc"))
	if err != nil || string(sidecar) != l.Content || !strings.Contains(string(sidecar), "[offset:+450]") {
		t.Fatalf("sidecar = %q, %v", sidecar, err)
	}

	// A can change their mind repeatedly; the old vote is replaced, not added.
	l, err = svc.SetUserOffset(ctx, id, userA.ID, -100)
	if err != nil {
		t.Fatalf("A second vote: %v", err)
	}
	// Votes [-100, 400] -> 150.
	if got := OffsetMs(l.Content); got != 150 {
		t.Fatalf("updated consensus = %d, want 150", got)
	}
	if got, _ := svc.EffectiveOffset(ctx, id, userA.ID); got != -100 {
		t.Fatalf("A updated effective = %d, want -100", got)
	}

	// Invalid values are rejected and plain lyrics cannot be calibrated.
	if _, err := svc.SetUserOffset(ctx, id, userA.ID, 60001); err == nil {
		t.Fatal("out-of-range offset accepted")
	}
	if err := svc.ApplyText(ctx, id, "plain\n", "manual", ""); err != nil {
		t.Fatalf("apply plain: %v", err)
	}
	if votes, err := st.LyricOffsets(ctx, id); err != nil || len(votes) != 0 {
		t.Fatalf("votes after lyric replacement = %+v, %v", votes, err)
	}
	if _, err := svc.SetUserOffset(ctx, id, userA.ID, 100); err == nil {
		t.Fatal("plain lyric accepted")
	}
}
