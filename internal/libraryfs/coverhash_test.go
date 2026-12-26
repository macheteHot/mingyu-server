package libraryfs

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

func TestSplitCoverVersion(t *testing.T) {
	cases := []struct {
		in, base, version string
	}{
		{"al-1~3fa9c1d2a8b04e11", "al-1", "3fa9c1d2a8b04e11"},
		{"al-1", "al-1", ""},
		{"~abc", "", "abc"},
	}
	for _, tc := range cases {
		base, version := SplitCoverVersion(tc.in)
		if base != tc.base || version != tc.version {
			t.Fatalf("SplitCoverVersion(%q) = %q,%q want %q,%q", tc.in, base, version, tc.base, tc.version)
		}
	}
}

func TestVersionedCoverIDContentHash(t *testing.T) {
	dir := t.TempDir()
	if got := VersionedCoverID(dir, "al-missing"); got != "al-missing" {
		t.Fatalf("missing cover = %q", got)
	}
	if got := CoverHash(dir, "al-missing"); got != "" {
		t.Fatalf("missing hash = %q", got)
	}
	if got := VersionedCoverID("", "al-1"); got != "al-1" {
		t.Fatalf("empty covers dir = %q", got)
	}

	path := CoverPath(dir, "al-1")
	first := []byte("first-cover-bytes")
	if err := os.WriteFile(path, first, 0o644); err != nil {
		t.Fatal(err)
	}
	versioned := VersionedCoverID(dir, "al-1")
	base, version := SplitCoverVersion(versioned)
	if base != "al-1" || !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(version) {
		t.Fatalf("versioned = %q", versioned)
	}
	if again := VersionedCoverID(dir, versioned); again != versioned {
		t.Fatalf("idempotent versioned = %q want %q", again, versioned)
	}
	if same := VersionedCoverID(dir, "al-1"); same != versioned {
		t.Fatalf("unchanged cover version = %q want %q", same, versioned)
	}

	// Same length but different bytes: mtime distinguishes the rewrite.
	second := []byte("second-cover-byte")
	stamp := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(path, second, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	changed := VersionedCoverID(dir, "al-1")
	if base, _ := SplitCoverVersion(changed); changed == versioned || base != "al-1" {
		t.Fatalf("changed cover version = %q (old %q)", changed, versioned)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := CoverHash(filepath.Dir(path), "al-1"); got != "" {
		t.Fatalf("removed hash = %q", got)
	}
	if got := VersionedCoverID(dir, "al-1"); got != "al-1" {
		t.Fatalf("removed versioned = %q", got)
	}
}
