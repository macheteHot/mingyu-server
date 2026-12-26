package lyric

import (
	"context"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestConsensusInstrumental(t *testing.T) {
	votes := func(values ...bool) []store.LyricInstrumentalVote {
		out := make([]store.LyricInstrumentalVote, len(values))
		for i, v := range values {
			out[i] = store.LyricInstrumentalVote{Instrumental: v}
		}
		return out
	}
	if _, decided := ConsensusInstrumental(nil); decided {
		t.Fatal("empty vote should have no consensus")
	}
	if value, decided := ConsensusInstrumental(votes(true)); !decided || !value {
		t.Fatalf("single true = %v %v", value, decided)
	}
	if value, decided := ConsensusInstrumental(votes(false)); !decided || value {
		t.Fatalf("single false = %v %v", value, decided)
	}
	if _, decided := ConsensusInstrumental(votes(true, false)); decided {
		t.Fatal("tie should have no consensus")
	}
	if value, decided := ConsensusInstrumental(votes(true, false, true)); !decided || !value {
		t.Fatalf("majority true = %v %v", value, decided)
	}
	if value, decided := ConsensusInstrumental(votes(false, true, false)); !decided || value {
		t.Fatalf("majority false = %v %v", value, decided)
	}
}

func TestUserInstrumentalVotesAndEffective(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	userA, err := st.EnsureDevUser(ctx, "user-a")
	if err != nil {
		t.Fatal(err)
	}
	userB, err := st.EnsureDevUser(ctx, "user-b")
	if err != nil {
		t.Fatal(err)
	}
	userC, err := st.EnsureDevUser(ctx, "user-c")
	if err != nil {
		t.Fatal(err)
	}
	effective := func(userID string) bool {
		t.Helper()
		got, err := svc.EffectiveInstrumentalFor(ctx, id, userID)
		if err != nil {
			t.Fatalf("effective(%s): %v", userID, err)
		}
		return got
	}
	if effective(userA.ID) || effective(userB.ID) {
		t.Fatal("default should not be instrumental")
	}

	// A votes instrumental; A owns the vote and B follows the majority.
	if err := svc.SetUserInstrumental(ctx, id, userA.ID, true); err != nil {
		t.Fatal(err)
	}
	if !effective(userA.ID) || !effective(userB.ID) {
		t.Fatal("single instrumental vote should apply to A and B")
	}

	// B votes non-instrumental: A keeps their vote, B keeps theirs, and the tie
	// falls back to the non-instrumental default.
	if err := svc.SetUserInstrumental(ctx, id, userB.ID, false); err != nil {
		t.Fatal(err)
	}
	if !effective(userA.ID) || effective(userB.ID) || effective(userC.ID) {
		t.Fatal("unexpected effective states after tie vote")
	}

	// C breaks the tie in favor of instrumental; B still keeps their own vote.
	if err := svc.SetUserInstrumental(ctx, id, userC.ID, true); err != nil {
		t.Fatal(err)
	}
	if !effective(userA.ID) || effective(userB.ID) || !effective(userC.ID) || !effective("new-user") {
		t.Fatal("majority instrumental should apply to non-voters")
	}

	// Repeating a vote replaces it; majority flips to non-instrumental while C
	// still has their own instrumental view.
	if err := svc.SetUserInstrumental(ctx, id, userA.ID, false); err != nil {
		t.Fatal(err)
	}
	if effective(userA.ID) || effective(userB.ID) || !effective(userC.ID) || effective("new-user") {
		t.Fatal("majority false should apply to non-voters")
	}

	// With no votes, the admin override is the fallback.
	var extraID string
	if err := st.DB().QueryRow(`select id from track where id = ?`, id).Scan(&extraID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLyricInstrumentalOverride(ctx, id, "instrumental", userA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, `delete from lyric_instrumental_vote where track_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if !effective("new-user") {
		t.Fatal("admin override fallback should be instrumental")
	}
	if err := svc.SetUserInstrumental(ctx, id, "missing-user", true); err == nil {
		t.Fatal("missing user should be rejected")
	}
	if err := svc.SetUserInstrumental(ctx, "so-missing", userA.ID, true); err == nil {
		t.Fatal("missing track should be rejected")
	}
}
