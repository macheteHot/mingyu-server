package store

import "testing"

func TestMigrateArtistCreditsSplitsCombinedCredit(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	if _, err := st.DB().Exec(`insert into library (id, name, root_path) values (1, 'music', '/tmp')`); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertArtist(ctx, Artist{ID: "ar-legacy", Name: "花粥/王勝娚", SortName: "花粥/王勝娚"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertTrack(ctx, Track{
		ID: "so-1", LibraryID: 1, ArtistID: "ar-legacy", ArtistName: "花粥/王勝娚",
		AlbumID: "al-1", Title: "Song", SortTitle: "Song", FilePath: "a/song.mp3", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
	tx, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`delete from setting where key = 'artist_credit.version'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`delete from track_artist where track_id = 'so-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`update track set artist_id = 'ar-legacy', artist_credit = '' where id = 'so-1'`); err != nil {
		t.Fatal(err)
	}
	if err := migrateArtistCredits(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	track, err := st.Track(ctx, "so-1")
	if err != nil {
		t.Fatal(err)
	}
	if track.ArtistID != artistIDFor("花粥") || track.ArtistCredit != "花粥/王勝娚" {
		t.Fatalf("track = %+v", track)
	}
	if len(track.Artists) != 2 || track.Artists[0].Name != "花粥" || track.Artists[1].Name != "王勝娚" {
		t.Fatalf("artists = %+v", track.Artists)
	}
}

func TestAlbumArtistCreditsRetargetAndHiddenArtists(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	if _, err := st.DB().Exec(`insert into library (id, name, root_path) values (1, 'music', '/tmp')`); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertArtist(ctx, Artist{ID: "ar-combined", Name: "伍佰 & China Blue", SortName: "伍佰 & China Blue"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAlbum(ctx, Album{ID: "al-1", Name: "Album", ArtistID: "ar-combined", ArtistName: "伍佰 & China Blue", SongCount: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertTrack(ctx, Track{
		ID: "so-1", LibraryID: 1, ArtistID: "ar-combined", ArtistName: "伍佰 & China Blue",
		AlbumID: "al-1", Title: "Song", SortTitle: "Song", FilePath: "a/song.mp3", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
	tx, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`delete from setting where key like 'album_artist_credit.%' or key like 'artist_credit.%'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`delete from track_artist`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`update track set artist_id = 'ar-combined', artist_credit = '' where id = 'so-1'`); err != nil {
		t.Fatal(err)
	}
	if err := migrateArtistCredits(tx); err != nil {
		t.Fatal(err)
	}
	if err := migrateAlbumArtistCredits(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	album, err := st.Album(ctx, "al-1")
	if err != nil {
		t.Fatal(err)
	}
	if album.ArtistID != artistIDFor("伍佰") || album.ArtistName != "伍佰" {
		t.Fatalf("album = %+v", album)
	}
	if _, err := st.ArtistDetailV1(ctx, "ar-combined"); err == nil {
		t.Fatal("old combined artist should be hidden from detail")
	}
	artists, _, _, err := st.Search(ctx, "伍佰", 10, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range artists {
		if a.ID == "ar-combined" {
			t.Fatalf("old combined artist leaked into search: %+v", artists)
		}
	}
}
