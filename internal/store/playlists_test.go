package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestPlaylistAddedOrderSurvivesReordering(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u, err := st.EnsureDevUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreatePlaylist(ctx, u.ID, "bad", []string{"a", "b", "a"}); !errors.Is(err, ErrPlaylistDuplicate) {
		t.Fatalf("duplicate create err = %v", err)
	}
	p, err := st.CreatePlaylist(ctx, u.ID, "songs", []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := st.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || !slices.Equal(before, []string{"b", "a"}) {
		t.Fatal(before, err)
	}
	if err := st.EditPlaylist(ctx, u.ID, p.ID, &PlaylistEdit{Remove: []int{0}, Revision: &p.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdatePlaylist(ctx, u.ID, p.ID, "renamed", "", nil, []string{"c", "c"}, nil); !errors.Is(err, ErrPlaylistDuplicate) {
		t.Fatalf("duplicate add err = %v", err)
	}
	if err := st.UpdatePlaylist(ctx, u.ID, p.ID, "renamed", "", nil, []string{"c"}, nil); err != nil {
		t.Fatal(err)
	}
	after, err := st.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || !slices.Equal(after, []string{"c", "a"}) {
		t.Fatal(after, err)
	}
	if err := st.ReplacePlaylist(ctx, u.ID, p.ID, "", []string{"c", "a", "d", "c"}); !errors.Is(err, ErrPlaylistDuplicate) {
		t.Fatalf("duplicate replace err = %v", err)
	}
	if err := st.ReplacePlaylist(ctx, u.ID, p.ID, "", []string{"c", "a", "d"}); err != nil {
		t.Fatal(err)
	}
	final, err := st.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || !slices.Equal(final, []string{"d", "c", "a"}) {
		t.Fatal(final, err)
	}
}

func TestPlaylistRevisionAndAtomicReplace(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	user, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	p, err := st.CreatePlaylist(ctx, user.ID, "mix", []string{"so-one", "so-two"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if p.Revision != 1 || p.ChangedAt == "" {
		t.Fatalf("created playlist = %+v", p)
	}
	firstChanged := p.ChangedAt

	if err := st.ReplacePlaylist(ctx, user.ID, p.ID, "mix v2", []string{"so-three"}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	got, err := st.Playlist(ctx, user.ID, p.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.ID != p.ID || got.Name != "mix v2" || got.Revision != 2 {
		t.Fatalf("replaced playlist = %+v", got)
	}
	if got.ChangedAt == firstChanged {
		t.Fatalf("changed did not advance: %q", got.ChangedAt)
	}
	ids, err := st.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || len(ids) != 1 || ids[0] != "so-three" {
		t.Fatalf("ids = %v, %v", ids, err)
	}

	// A second replacement within the same second must still be distinguishable.
	if err := st.ReplacePlaylist(ctx, user.ID, p.ID, "", []string{"so-four", "so-five"}); err != nil {
		t.Fatalf("replace 2: %v", err)
	}
	got2, err := st.Playlist(ctx, user.ID, p.ID)
	if err != nil {
		t.Fatalf("load 2: %v", err)
	}
	if got2.Revision != 3 || got2.ChangedAt == got.ChangedAt {
		t.Fatalf("second replace = %+v (previous %+v)", got2, got)
	}
	ids, err = st.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || len(ids) != 2 || ids[0] != "so-five" || ids[1] != "so-four" {
		t.Fatalf("ids 2 = %v, %v", ids, err)
	}
}

func TestPlaylistUpdateIsAtomicAndBumpsRevision(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	user, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	p, err := st.CreatePlaylist(ctx, user.ID, "mix", []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	public := true
	if err := st.UpdatePlaylist(ctx, user.ID, p.ID, "renamed", "note", &public, []string{"d"}, []int{1}); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := st.Playlist(ctx, user.ID, p.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Name != "renamed" || got.Comment != "note" || !got.Public || got.Revision != 2 {
		t.Fatalf("updated playlist = %+v", got)
	}
	ids, err := st.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || !slices.Equal(ids, []string{"d", "c", "a"}) {
		t.Fatalf("ids = %v, %v", ids, err)
	}
}

func TestOwnedPlaylistsAreSeparate(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	alice, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	aliceOwn, err := st.CreatePlaylist(ctx, alice.ID, "alice own", nil)
	if err != nil {
		t.Fatal(err)
	}
	bobPublic, err := st.CreatePlaylist(ctx, bob.ID, "bob public", nil)
	if err != nil {
		t.Fatal(err)
	}
	pub := true
	if err := st.UpdatePlaylist(ctx, bob.ID, bobPublic.ID, "", "", &pub, nil, nil); err != nil {
		t.Fatal(err)
	}

	owned, err := st.OwnedPlaylists(ctx, alice.ID)
	if err != nil || len(owned) != 1 || owned[0].ID != aliceOwn.ID {
		t.Fatalf("owned playlists = %+v, %v", owned, err)
	}
	if _, err := st.OwnedPlaylist(ctx, alice.ID, bobPublic.ID); err != ErrNotFound {
		t.Fatalf("owned lookup of other's playlist err = %v", err)
	}
}
