package scanner

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestTrackNoPrefersTagThenFilename(t *testing.T) {
	cases := []struct {
		tag, name string
		want      int
	}{
		{"7", "01 Song.m4a", 7},
		{"", "01 Song.m4a", 1},
		{"", "Song.m4a", 0},
	}
	for _, c := range cases {
		if got := trackNo(c.tag, c.name); got != c.want {
			t.Errorf("trackNo(%q, %q) = %d, want %d", c.tag, c.name, got, c.want)
		}
	}
}

func TestOriginCompatibleAllowsOrganizedFileWithoutSuffix(t *testing.T) {
	downloaded := store.TrackCandidate{OriginType: "example", OriginID: "abc123"}
	if !originCompatible(downloaded, store.Track{}) {
		t.Fatal("organized file without [id] must match the old downloaded row")
	}

	other := store.Track{OriginType: "other", OriginID: "BV1BZbSzZEGT"}
	if originCompatible(downloaded, other) {
		t.Fatal("different origins must not match")
	}

	local := store.TrackCandidate{}
	if originCompatible(local, store.Track{OriginType: "example", OriginID: "abc123"}) {
		t.Fatal("a local row must not become a downloaded track")
	}
}

func TestCopyDirCoverMatchesCase(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("jpeg-bytes")
	if err := os.WriteFile(filepath.Join(album, "Folder.JPG"), want, 0o644); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(dir, "cover.jpg")
	s := &Scanner{}
	if !s.copyDirCover(filepath.Join(album, "01 Song.flac"), dest, "al-test") {
		t.Fatal("copyDirCover did not find Folder.JPG")
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("cover = %q, want %q", got, want)
	}
}

// The organizer used to copy the placeholder into the album folder; that
// gradient must not be mistaken for artwork.
func TestCopyDirCoverIgnoresPlaceholder(t *testing.T) {
	dir := t.TempDir()
	album := filepath.Join(dir, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	placeholder, err := placeholderJPEG("al-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "cover.jpg"), placeholder, 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "cover.jpg")
	s := &Scanner{}
	if s.copyDirCover(filepath.Join(album, "01 Song.flac"), dest, "al-test") {
		t.Fatal("placeholder was copied as real artwork")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("destination should not exist")
	}
}

func TestCleanTagFallsBackOnMojibake(t *testing.T) {
	if got := cleanTag("\ufffd\ufffd\ufffd\ufffd"); got != "" {
		t.Fatalf("mojibake tag = %q, want empty", got)
	}
	if got := cleanTag("凤凰传奇"); got != "凤凰传奇" {
		t.Fatalf("clean tag = %q", got)
	}
	artist, album := pathArtistAlbum("凤凰传奇/最好的时代/01 自由自在.wav")
	if artist != "凤凰传奇" || album != "最好的时代" {
		t.Fatalf("path fallback = %q / %q", artist, album)
	}
	if artist, album := pathArtistAlbum(".incoming/ex-abc/Song [abc].m4a"); artist != "" || album != "" {
		t.Fatalf("staging fallback = %q / %q", artist, album)
	}
}
