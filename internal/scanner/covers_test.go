package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

// The generated gradient must be recognisable byte for byte, because that is
// how a later scan decides a placeholder may be replaced by real artwork.
func TestPlaceholderDetection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cover.jpg")
	if err := writePlaceholder(path, "al-abc"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !isPlaceholderCover(path, "al-abc") {
		t.Fatal("own placeholder not recognised")
	}
	if isPlaceholderCover(path, "al-other") {
		t.Fatal("placeholder of another album was accepted")
	}

	// Any other image counts as real artwork.
	real := filepath.Join(dir, "real.jpg")
	if err := os.WriteFile(real, []byte{0xFF, 0xD8, 0xFF, 0x01, 0x02}, 0o644); err != nil {
		t.Fatalf("write real: %v", err)
	}
	if isPlaceholderCover(real, "al-abc") {
		t.Fatal("a real image was taken for the placeholder")
	}
	if kind := coverKindOf(real, "al-abc"); kind != "real" {
		t.Fatalf("coverKindOf(real) = %q", kind)
	}
	if kind := coverKindOf(filepath.Join(dir, "missing.jpg"), "al-abc"); kind != "placeholder" {
		t.Fatalf("coverKindOf(missing) = %q", kind)
	}
}
