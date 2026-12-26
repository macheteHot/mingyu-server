package libraryfs

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"sync"
)

const (
	// CoverVersionSep separates a cover id from its content hash in API DTOs
	// and media URLs: "al-123~3fa9c1d2a8b04e11".
	CoverVersionSep = "~"
	coverHashBytes  = 8
)

type coverHashEntry struct {
	size    int64
	modTime int64
	hash    string
}

var coverHashes = struct {
	sync.Mutex
	entries map[string]coverHashEntry
}{entries: map[string]coverHashEntry{}}

// SplitCoverVersion splits a possibly versioned cover id into its bare id and
// content-hash suffix. An unversioned id returns an empty version.
func SplitCoverVersion(id string) (base, version string) {
	if i := strings.Index(id, CoverVersionSep); i >= 0 {
		return id[:i], id[i+len(CoverVersionSep):]
	}
	return id, ""
}

// CoverHash returns a short content hash of the cached cover file for id. The
// hash is empty when the file is missing or unreadable. Results are cached by
// path, size and mtime so unchanged files are not re-read.
func CoverHash(coversDir, id string) string {
	base, _ := SplitCoverVersion(id)
	if coversDir == "" || base == "" {
		return ""
	}
	path := CoverPath(coversDir, base)
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() == 0 {
		coverHashes.Lock()
		delete(coverHashes.entries, path)
		coverHashes.Unlock()
		return ""
	}
	size, modTime := st.Size(), st.ModTime().UnixNano()
	coverHashes.Lock()
	entry, ok := coverHashes.entries[path]
	coverHashes.Unlock()
	if ok && entry.size == size && entry.modTime == modTime {
		return entry.hash
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	sum := h.Sum(nil)
	hash := hex.EncodeToString(sum[:coverHashBytes])
	coverHashes.Lock()
	coverHashes.entries[path] = coverHashEntry{size: size, modTime: modTime, hash: hash}
	coverHashes.Unlock()
	return hash
}

// VersionedCoverID returns id with a content-hash suffix for cache busting.
// Missing files stay unversioned so callers keep their existing id.
func VersionedCoverID(coversDir, id string) string {
	base, _ := SplitCoverVersion(id)
	if base == "" {
		return ""
	}
	hash := CoverHash(coversDir, base)
	if hash == "" {
		return base
	}
	return base + CoverVersionSep + hash
}
