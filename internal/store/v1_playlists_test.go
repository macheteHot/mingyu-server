package store

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func v1EntryTrackIDs(entries []PlaylistEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.TrackID
	}
	return out
}

func v1EntryIDs(entries []PlaylistEntry) []int64 {
	out := make([]int64, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}
	return out
}

func TestV1PlaylistCreateOrderAndPublicFlag(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u, err := st.EnsureDevUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreatePlaylistV1(ctx, u.ID, "bad", true, []string{"so-1", "so-2", "so-1"}); !errors.Is(err, ErrPlaylistDuplicate) {
		t.Fatalf("duplicate create err = %v", err)
	}
	p, err := st.CreatePlaylistV1(ctx, u.ID, "road trip", true, []string{"so-1", "so-2"})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.OwnerID != u.ID || p.Name != "road trip" || !p.Public {
		t.Fatalf("created playlist = %+v", p)
	}
	if p.Revision != 1 || p.CreatedAt == "" || p.ChangedAt == "" || p.SongCount != 2 {
		t.Fatalf("created metadata = %+v", p)
	}

	entries, err := st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := v1EntryTrackIDs(entries); !slices.Equal(got, []string{"so-1", "so-2"}) {
		t.Fatalf("entries = %v", got)
	}
	for _, e := range entries {
		if e.ID == 0 || e.AddedAt == 0 {
			t.Fatalf("entry = %+v", e)
		}
	}
	if entries[0].AddedAt <= entries[1].AddedAt {
		t.Fatalf("added_at not strictly descending: %+v", entries)
	}
}

func TestV1PlaylistAddTopBottomAndStableEntryIDs(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u, err := st.EnsureDevUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePlaylistV1(ctx, u.ID, "mix", false, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	origIDs := map[string]int64{}
	for _, e := range entries {
		origIDs[e.TrackID] = e.ID
	}

	// top: given order appears first, in the given order.
	rev := p.Revision
	if err := st.AddPlaylistEntries(ctx, u.ID, p.ID, []string{"x", "y"}, "top", &rev); err != nil {
		t.Fatal(err)
	}
	// bottom: given order appears last, in the given order.
	if err := st.AddPlaylistEntries(ctx, u.ID, p.ID, []string{"m", "n"}, "bottom", nil); err != nil {
		t.Fatal(err)
	}
	// empty add is a no-op and does not bump revision.
	beforeNoop, err := st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddPlaylistEntries(ctx, u.ID, p.ID, nil, "top", nil); err != nil {
		t.Fatal(err)
	}
	// Adding an existing or repeated id fails without changing the playlist.
	for _, ids := range [][]string{{"a"}, {"x"}, {"z", "z"}} {
		err := st.AddPlaylistEntries(ctx, u.ID, p.ID, ids, "top", &beforeNoop.Revision)
		if !errors.Is(err, ErrPlaylistDuplicate) {
			t.Fatalf("duplicate add %v err = %v", ids, err)
		}
	}
	afterNoop, err := st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterNoop.Revision != beforeNoop.Revision {
		t.Fatalf("rejected add bumped revision: %d -> %d", beforeNoop.Revision, afterNoop.Revision)
	}

	entries, err = st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"x", "y", "a", "b", "m", "n"}
	if got := v1EntryTrackIDs(entries); !slices.Equal(got, want) {
		t.Fatalf("entries order = %v, want %v", got, want)
	}
	// Original rows keep their ids after additions.
	seenIDs := map[int64]bool{}
	for _, e := range entries {
		if seenIDs[e.ID] {
			t.Fatalf("duplicate entry id %d", e.ID)
		}
		seenIDs[e.ID] = true
		if orig, ok := origIDs[e.TrackID]; ok && e.ID != orig {
			t.Fatalf("entry id for %q changed: %d -> %d", e.TrackID, orig, e.ID)
		}
	}
}

func TestV1PlaylistRemoveEntry(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u, err := st.EnsureDevUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePlaylistV1(ctx, u.ID, "mix", false, []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	keep := entries[0].ID
	drop := entries[1].ID
	rev := p.Revision
	if err := st.RemovePlaylistEntry(ctx, u.ID, p.ID, drop, &rev); err != nil {
		t.Fatal(err)
	}
	// Removing the same entry again reports missing entry.
	if err := st.RemovePlaylistEntry(ctx, u.ID, p.ID, drop, nil); !errors.Is(err, ErrPlaylistEntryNotFound) {
		t.Fatalf("second remove err = %v", err)
	}
	entries, err = st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := v1EntryTrackIDs(entries); !slices.Equal(got, []string{"a", "c"}) {
		t.Fatalf("entries after remove = %v", got)
	}
	if entries[0].ID != keep {
		t.Fatalf("remaining entry id changed: %d -> %d", keep, entries[0].ID)
	}
	// Entry from another playlist cannot be removed via this playlist.
	other, err := st.CreatePlaylistV1(ctx, u.ID, "other", false, []string{"z"})
	if err != nil {
		t.Fatal(err)
	}
	otherEntries, err := st.PlaylistEntries(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RemovePlaylistEntry(ctx, u.ID, p.ID, otherEntries[0].ID, nil); !errors.Is(err, ErrPlaylistEntryNotFound) {
		t.Fatalf("cross-playlist remove err = %v", err)
	}
}

func TestV1PlaylistReorder(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u, err := st.EnsureDevUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePlaylistV1(ctx, u.ID, "mix", false, []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := v1EntryIDs(entries)
	beforeAdded := map[int64]int64{}
	for _, e := range entries {
		beforeAdded[e.ID] = e.AddedAt
	}

	// Invalid orders: missing, extra, duplicate, wrong length.
	badOrders := [][]int64{
		{ids[0], ids[1]},
		{ids[0], ids[1], ids[2], 999999},
		{ids[0], ids[0], ids[1]},
		{ids[2], ids[1], 999999},
	}
	for _, bad := range badOrders {
		if err := st.ReorderPlaylistEntries(ctx, u.ID, p.ID, bad, nil); !errors.Is(err, ErrPlaylistOrder) {
			t.Fatalf("reorder %v err = %v, want ErrPlaylistOrder", bad, err)
		}
	}
	// Failed reorders did not change revision/order.
	unchanged, err := st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Revision != p.Revision {
		t.Fatalf("invalid reorder bumped revision: %d -> %d", p.Revision, unchanged.Revision)
	}

	wantOrder := []int64{ids[2], ids[0], ids[1]}
	rev := p.Revision
	if err := st.ReorderPlaylistEntries(ctx, u.ID, p.ID, wantOrder, &rev); err != nil {
		t.Fatal(err)
	}
	entries, err = st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := v1EntryIDs(entries); !slices.Equal(got, wantOrder) {
		t.Fatalf("reordered ids = %v, want %v", got, wantOrder)
	}
	for _, e := range entries {
		if e.AddedAt == 0 || e.AddedAt == beforeAdded[e.ID] {
			t.Fatalf("entry %d added_at not rewritten: %d", e.ID, e.AddedAt)
		}
	}
	// Row ids are unchanged.
	if !slices.Equal(v1EntryIDs(entries), wantOrder) {
		t.Fatal("entry ids changed during reorder")
	}
	if entries[0].AddedAt <= entries[1].AddedAt || entries[1].AddedAt <= entries[2].AddedAt {
		t.Fatalf("reordered added_at not strictly descending: %+v", entries)
	}
	got, err := st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != p.Revision+1 {
		t.Fatalf("revision after reorder = %d, want %d", got.Revision, p.Revision+1)
	}
}

func TestV1PlaylistRevisionAndChangedMonotonic(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u, err := st.EnsureDevUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePlaylistV1(ctx, u.ID, "mix", false, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	checkChanged := func(prev string, current *Playlist) time.Time {
		t.Helper()
		pt, err := time.Parse(time.RFC3339, prev)
		if err != nil {
			t.Fatal(err)
		}
		ct, err := time.Parse(time.RFC3339, current.ChangedAt)
		if err != nil {
			t.Fatal(err)
		}
		if !ct.After(pt) {
			t.Fatalf("changed_at not strictly increasing: %q -> %q", prev, current.ChangedAt)
		}
		return ct
	}
	lastChanged := p.ChangedAt
	lastRevision := p.Revision

	// Metadata update with matching revision.
	newName := "renamed"
	pub := true
	rev := p.Revision
	if err := st.UpdatePlaylistV1(ctx, u.ID, p.ID, &newName, &pub, &rev); err != nil {
		t.Fatal(err)
	}
	got, err := st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "renamed" || !got.Public || got.Revision != lastRevision+1 {
		t.Fatalf("updated playlist = %+v", got)
	}
	lastChanged = checkChanged(lastChanged, got).Format(time.RFC3339)
	lastRevision = got.Revision

	// Stale revision conflicts on every mutation.
	stale := p.Revision // old revision 1
	if err := st.UpdatePlaylistV1(ctx, u.ID, p.ID, &newName, nil, &stale); !errors.Is(err, ErrPlaylistChanged) {
		t.Fatalf("update stale err = %v", err)
	}
	if err := st.AddPlaylistEntries(ctx, u.ID, p.ID, []string{"b"}, "top", &stale); !errors.Is(err, ErrPlaylistChanged) {
		t.Fatalf("add stale err = %v", err)
	}
	if err := st.RemovePlaylistEntry(ctx, u.ID, p.ID, 1, &stale); !errors.Is(err, ErrPlaylistChanged) {
		t.Fatalf("remove stale err = %v", err)
	}
	if err := st.ReorderPlaylistEntries(ctx, u.ID, p.ID, []int64{1}, &stale); !errors.Is(err, ErrPlaylistChanged) {
		t.Fatalf("reorder stale err = %v", err)
	}
	if err := st.DeletePlaylistV1(ctx, u.ID, p.ID, &stale); !errors.Is(err, ErrPlaylistChanged) {
		t.Fatalf("delete stale err = %v", err)
	}
	// Still present and unchanged.
	got, err = st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != lastRevision {
		t.Fatalf("stale attempts changed revision: %d -> %d", lastRevision, got.Revision)
	}

	// Add with matching revision.
	rev = got.Revision
	if err := st.AddPlaylistEntries(ctx, u.ID, p.ID, []string{"b"}, "top", &rev); err != nil {
		t.Fatal(err)
	}
	got, err = st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != lastRevision+1 {
		t.Fatalf("add revision = %d, want %d", got.Revision, lastRevision+1)
	}
	lastChanged = checkChanged(lastChanged, got).Format(time.RFC3339)
	lastRevision = got.Revision

	// Remove with matching revision.
	entries, err := st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	rev = got.Revision
	if err := st.RemovePlaylistEntry(ctx, u.ID, p.ID, entries[0].ID, &rev); err != nil {
		t.Fatal(err)
	}
	got, err = st.OwnedPlaylist(ctx, u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != lastRevision+1 {
		t.Fatalf("remove revision = %d, want %d", got.Revision, lastRevision+1)
	}
	lastChanged = checkChanged(lastChanged, got).Format(time.RFC3339)
}

func TestV1PlaylistOwnership(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	alice, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	priv, err := st.CreatePlaylistV1(ctx, alice.ID, "private", false, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	pubPlaylist, err := st.CreatePlaylistV1(ctx, alice.ID, "public", true, []string{"b"})
	if err != nil {
		t.Fatal(err)
	}

	// Owner access.
	got, err := st.OwnedPlaylist(ctx, alice.ID, priv.ID)
	if err != nil || got.ID != priv.ID || got.OwnerID != alice.ID {
		t.Fatalf("owner access = %+v, %v", got, err)
	}
	// Foreign playlists are hidden whether or not the public flag is set.
	if got, err = st.OwnedPlaylist(ctx, bob.ID, pubPlaylist.ID); !errors.Is(err, ErrNotFound) || got != nil {
		t.Fatalf("foreign public access = %+v, %v", got, err)
	}
	if got, err = st.OwnedPlaylist(ctx, bob.ID, priv.ID); !errors.Is(err, ErrNotFound) || got != nil {
		t.Fatalf("foreign private access = %+v, %v", got, err)
	}
	if _, err := st.OwnedPlaylist(ctx, bob.ID, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing access err = %v", err)
	}

	// Mutations by a non-owner return forbidden and leave the playlist intact.
	name := "hacked"
	if err := st.UpdatePlaylistV1(ctx, bob.ID, pubPlaylist.ID, &name, nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign update err = %v", err)
	}
	if err := st.AddPlaylistEntries(ctx, bob.ID, pubPlaylist.ID, []string{"x"}, "top", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign add err = %v", err)
	}
	if err := st.RemovePlaylistEntry(ctx, bob.ID, pubPlaylist.ID, 1, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign remove err = %v", err)
	}
	if err := st.ReorderPlaylistEntries(ctx, bob.ID, pubPlaylist.ID, nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign reorder err = %v", err)
	}
	if err := st.DeletePlaylistV1(ctx, bob.ID, pubPlaylist.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete err = %v", err)
	}
	// Missing playlist mutations return not found.
	if err := st.DeletePlaylistV1(ctx, alice.ID, "missing", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v", err)
	}
	if err := st.UpdatePlaylistV1(ctx, alice.ID, priv.ID, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err = st.OwnedPlaylist(ctx, alice.ID, pubPlaylist.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "public" || got.Revision != pubPlaylist.Revision {
		t.Fatalf("foreign mutation changed playlist: %+v", got)
	}
}

func TestV1PlaylistDelete(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u, err := st.EnsureDevUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePlaylistV1(ctx, u.ID, "temp", false, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	rev := p.Revision
	if err := st.DeletePlaylistV1(ctx, u.ID, p.ID, &rev); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OwnedPlaylist(ctx, u.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("load deleted err = %v", err)
	}
	entries, err := st.PlaylistEntries(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries after delete = %+v", entries)
	}
	if err := st.DeletePlaylistV1(ctx, u.ID, p.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
}
