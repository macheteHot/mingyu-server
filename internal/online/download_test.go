package online

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindDownloadedIgnoresImages(t *testing.T) {
	dir := t.TempDir()
	cover := filepath.Join(dir, "Song [abc123].jpg")
	if err := os.WriteFile(cover, []byte("cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findDownloaded(dir, "abc123"); got != "" {
		t.Fatalf("findDownloaded returned the image %q", got)
	}

	audio := filepath.Join(dir, "Song [abc123].m4a")
	if err := os.WriteFile(audio, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findDownloaded(dir, "abc123"); got != audio {
		t.Fatalf("findDownloaded = %q, want %q", got, audio)
	}
}

func TestLooksTruncated(t *testing.T) {
	cases := []struct {
		actual, expected float64
		want             bool
	}{
		{30, 266, true},   // VIP preview
		{60, 266, true},   // longer preview
		{200, 266, false}, // a real track with a different master
		{30, 40, false},   // short song, only 10s off
		{0, 266, false},   // probe failed
		{266, 266, false},
	}
	for _, tc := range cases {
		if got := looksTruncated(tc.actual, tc.expected); got != tc.want {
			t.Errorf("looksTruncated(%v, %v) = %v, want %v", tc.actual, tc.expected, got, tc.want)
		}
	}
}
