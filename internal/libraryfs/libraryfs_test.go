package libraryfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileID(t *testing.T) {
	url := "https://example.com/watch?v=abc123"
	token := FileID(url)
	if token == "" || token == url {
		t.Fatalf("FileID(%q) = %q, want a safe token", url, token)
	}
	if got := FileID("abc123"); got != "abc123" {
		t.Fatalf("FileID(simple id) = %q, want unchanged", got)
	}
	long := "https://example.com/" + strings.Repeat("a", 300)
	if got := FileID(long); !strings.HasPrefix(got, "~h-") {
		t.Fatalf("FileID(long url) = %q, want a hash token", got)
	}
}

func TestTitleFromName(t *testing.T) {
	cases := map[string]string{
		"01 Song [Bbp9ZaJD_eA].m4a": "Song",
		"01. Song.m4a":              "Song",
		"Song Title.m4a":            "Song Title",
	}
	for name, want := range cases {
		if got := TitleFromName(name); got != want {
			t.Errorf("TitleFromName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSplitTrackTitle(t *testing.T) {
	cases := []struct {
		title   string
		trackNo int
		wantNo  int
		want    string
	}{
		{"01.七里香", 2, 1, "七里香"},
		{"08. 北京爱情", 8, 8, "北京爱情"},
		{"01 七里香", 1, 1, "七里香"},
		{"10 为你我受冷风吹", 10, 10, "为你我受冷风吹"},
		{"01 Intro", 1, 1, "Intro"},
		{"7 Years & 50 Days", 2, 0, "7 Years & 50 Days"},
		{"25 Minutes", 18, 0, "25 Minutes"},
		{"26 Lettaz in da Alphabet", 6, 0, "26 Lettaz in da Alphabet"},
		{"9.95", 8, 0, "9.95"},
		{"2002年的第一场雪", 1, 0, "2002年的第一场雪"},
		{"七里香", 2, 0, "七里香"},
	}
	for _, c := range cases {
		gotNo, got := SplitTrackTitle(c.title, c.trackNo)
		if gotNo != c.wantNo || got != c.want {
			t.Errorf("SplitTrackTitle(%q, %d) = %d, %q; want %d, %q",
				c.title, c.trackNo, gotNo, got, c.wantNo, c.want)
		}
	}
}

func TestTrackNoFromName(t *testing.T) {
	cases := map[string]int{
		"01 Song [id].m4a": 1,
		"2024 Song.m4a":    2024,
		"Song.m4a":         0,
	}
	for name, want := range cases {
		if got := TrackNoFromName(name); got != want {
			t.Errorf("TrackNoFromName(%q) = %d, want %d", name, got, want)
		}
	}
}

func TestSanitizeSegment(t *testing.T) {
	cases := map[string]string{
		" a / b ": "a - b",
		"..":      "",
		".":       "",
	}
	for in, want := range cases {
		if got := SanitizeSegment(in); got != want {
			t.Errorf("SanitizeSegment(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SanitizeSegment(strings.Repeat("a", 100)); len([]rune(got)) != 80 {
		t.Errorf("SanitizeSegment long input has %d runes, want 80", len([]rune(got)))
	}
}

func TestOrganizePath(t *testing.T) {
	cases := []struct {
		in   TrackPath
		want string
	}{
		{TrackPath{Artist: "Artist", Album: "Album", Title: "Song", TrackNo: 3, Suffix: "m4a"}, "Artist/Album/03 Song.m4a"},
		{TrackPath{Artist: "Artist", Album: "Album", Title: "Song", TrackNo: 3, DiscNo: 2, Suffix: "flac"}, "Artist/Album/2-03 Song.flac"},
		{TrackPath{Artist: "Artist", Album: "Album", Title: "Song", DiscNo: 2, Suffix: "opus"}, "Artist/Album/2-Song.opus"},
		{TrackPath{Title: "Song", FilePath: "x/y.mp3"}, "Unknown Artist/Unknown Album/Song.mp3"},
		{TrackPath{}, "Unknown Artist/Unknown Album/Untitled.m4a"},
	}
	for _, c := range cases {
		if got := OrganizePath(c.in); got != c.want {
			t.Errorf("OrganizePath(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStagingLayout(t *testing.T) {
	if got := StagingDir("/lib", "ex", "abc"); got != filepath.Join("/lib", IncomingDir, "ex-abc") {
		t.Errorf("StagingDir = %q", got)
	}
	if got := StagingAudioName("Song", "abc", ".M4A"); got != "Song [abc].m4a" {
		t.Errorf("StagingAudioName = %q", got)
	}
	if got := SidecarCoverPath("/lib/Song [abc].m4a"); got != "/lib/Song [abc].jpg" {
		t.Errorf("SidecarCoverPath = %q", got)
	}
}

func TestUniquePath(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.m4a")
	if err := os.WriteFile(first, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := UniquePath(first)
	if second != filepath.Join(dir, "a (2).m4a") {
		t.Fatalf("UniquePath = %q", second)
	}
	if err := os.WriteFile(second, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := UniquePath(first); got != filepath.Join(dir, "a (3).m4a") {
		t.Fatalf("UniquePath = %q", got)
	}
}

func TestCoverPaths(t *testing.T) {
	if got := CoversDir("/data"); got != filepath.Join("/data", "covers") {
		t.Errorf("CoversDir = %q", got)
	}
	if got := CoverPath("/data/covers", "al-1"); got != filepath.Join("/data/covers", "al-1.jpg") {
		t.Errorf("CoverPath = %q", got)
	}
}
