// Package libraryfs owns the on-disk layout of the music library: where
// downloads are staged, how a track file is named, and what an organized album
// looks like.
package libraryfs

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// IncomingDir is the hidden staging area under the library root. Normal
	// scans skip it; downloads are indexed explicitly and moved later.
	IncomingDir = ".incoming"
	// CoverName is the per-album cover written by the organizer.
	CoverName = "cover.jpg"
)

// DirCoverNames lists the cover files a directory may already contain.
var DirCoverNames = []string{"cover.jpg", "folder.jpg", "front.jpg", "album.jpg", "cover.png"}

// TrackPath is the metadata needed to build an organized library path.
type TrackPath struct {
	Artist, Album, Title string
	TrackNo, DiscNo      int
	Suffix, FilePath     string
}

// CoversDir is where generated album covers live.
func CoversDir(dataDir string) string {
	return filepath.Join(dataDir, "covers")
}

// AvatarsDir is where per-user avatars live.
func AvatarsDir(dataDir string) string {
	return filepath.Join(dataDir, "avatars")
}

// AvatarPath returns the JPEG path for a user avatar.
func AvatarPath(avatarsDir, userID string) string {
	return filepath.Join(avatarsDir, userID+".jpg")
}

// AvatarInfo reports whether the user has an avatar and its version in
// milliseconds since the Unix epoch (file modification time).
func AvatarInfo(avatarsDir, userID string) (bool, int64) {
	st, err := os.Stat(AvatarPath(avatarsDir, userID))
	if err != nil || st.IsDir() {
		return false, 0
	}
	return true, st.ModTime().UnixMilli()
}

// StagingDir returns <library>/.incoming/<prefix>-<id>.
func StagingDir(libraryDir, prefix, id string) string {
	return filepath.Join(libraryDir, IncomingDir, prefix+"-"+id)
}

// OriginSuffix is the " [<id>]" marker appended to downloaded filenames.
func OriginSuffix(id string) string {
	return " [" + id + "]"
}

// StagingAudioName returns "<title> [<id>].<ext>". Callers must pass a
// non-empty title; the id keeps the scanner able to recover the origin.
func StagingAudioName(title, id, ext string) string {
	ext = strings.TrimPrefix(strings.ToLower(ext), ".")
	if ext == "" {
		ext = "m4a"
	}
	return SanitizeSegment(title) + OriginSuffix(id) + "." + ext
}

// FileID returns a filesystem-safe token for one source id. Simple ids are
// unchanged. A URL is encoded reversibly when short enough; very long URLs
// fall back to a hash and rely on the database row for their origin.
func FileID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	safe := len(id) <= 64
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		safe = false
		break
	}
	if safe {
		return id
	}
	// Keep the token short enough for <title> [<token>].<ext> to stay under
	// common 255-byte filename limits.
	enc := base64.RawURLEncoding.EncodeToString([]byte(id))
	if len(enc) <= 120 {
		return "~" + enc
	}
	sum := sha1.Sum([]byte(id))
	return "~h-" + hex.EncodeToString(sum[:8])
}

// SanitizeSegment makes one path component safe for the library. It mirrors the
// organizer's historical replacements, so existing libraries keep their shape.
func SanitizeSegment(s string) string {
	s = strings.TrimSpace(s)
	s = segmentReplacer.Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, ". ")
	if s == "" || s == "." || s == ".." {
		return ""
	}
	r := []rune(s)
	if len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

var segmentReplacer = strings.NewReplacer(
	"/", "-", "\\", "-", ":", "-", "*", "", "?", "", "\"", "'",
	"<", "", ">", "", "|", "-", "\x00", "",
)

// OrganizePath builds <Artist>/<Album>/<NN> <Title>.<ext> from track metadata.
func OrganizePath(t TrackPath) string {
	artist := SanitizeSegment(t.Artist)
	if artist == "" {
		artist = "Unknown Artist"
	}
	album := SanitizeSegment(t.Album)
	if album == "" {
		album = "Unknown Album"
	}
	title := SanitizeSegment(t.Title)
	if title == "" {
		title = "Untitled"
	}

	name := title
	switch {
	case t.TrackNo > 0 && t.DiscNo > 1:
		name = fmt.Sprintf("%d-%02d %s", t.DiscNo, t.TrackNo, title)
	case t.TrackNo > 0:
		name = fmt.Sprintf("%02d %s", t.TrackNo, title)
	case t.DiscNo > 1:
		name = fmt.Sprintf("%d-%s", t.DiscNo, title)
	}

	ext := strings.TrimPrefix(strings.ToLower(t.Suffix), ".")
	if ext == "" {
		ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(t.FilePath)), ".")
	}
	if ext == "" {
		ext = "m4a"
	}
	return path.Join(artist, album, name+"."+ext)
}

// UniquePath returns dst, or "<base> (n)<ext>" when dst already exists.
func UniquePath(dst string) string {
	ext := filepath.Ext(dst)
	base := strings.TrimSuffix(dst, ext)
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
}

// SidecarCoverPath is the .jpg written next to a downloaded audio file.
func SidecarCoverPath(audioPath string) string {
	return strings.TrimSuffix(audioPath, filepath.Ext(audioPath)) + ".jpg"
}

// SidecarLyricPath is the .lrc belonging to an audio file. It lives next to the
// audio with the same stem, so any music player can pick it up and the file
// moves with the track during 整理曲库.
func SidecarLyricPath(audioPath string) string {
	return strings.TrimSuffix(audioPath, filepath.Ext(audioPath)) + ".lrc"
}

// SidecarLyricPaths lists the lyric sidecars an audio file may have, in
// preference order. LRC is the format the server writes; TTML and Lyricsfile
// YAML are read-only inputs that are converted on import.
func SidecarLyricPaths(audioPath string) []string {
	base := strings.TrimSuffix(audioPath, filepath.Ext(audioPath))
	return []string{
		base + ".lrc", base + ".LRC",
		base + ".ttml", base + ".TTML",
		base + ".yrc", base + ".YRC",
		base + ".yaml", base + ".yml",
	}
}

// SidecarPaths lists the image files that may belong to an audio file.
func SidecarPaths(audioPath string) []string {
	base := strings.TrimSuffix(audioPath, filepath.Ext(audioPath))
	return []string{base + ".jpg", base + ".jpeg", base + ".png", base + ".webp"}
}

// CoverPath is the generated cover for an album.
func CoverPath(coversDir, albumID string) string {
	return filepath.Join(coversDir, albumID+".jpg")
}

// PlaylistCoverID is the coverArt id of a playlist. The "pl-" prefix follows
// Navidrome's convention, so clients that build the id from the playlist id
// instead of using the returned coverArt value still find the image.
func PlaylistCoverID(playlistID string) string {
	return "pl-" + playlistID
}

// PlaylistCoverPath is the admin-uploaded cover for a playlist. It lives next to
// the generated album covers, so getCoverArt serves it without extra plumbing.
func PlaylistCoverPath(coversDir, playlistID string) string {
	return CoverPath(coversDir, PlaylistCoverID(playlistID))
}

// CopyCover copies an album's generated cover into dir as cover.jpg.
func CopyCover(coversDir, albumID, dir string) {
	if albumID == "" {
		return
	}
	src, err := os.Open(CoverPath(coversDir, albumID))
	if err != nil {
		return
	}
	defer src.Close()
	dst, err := os.Create(filepath.Join(dir, CoverName))
	if err != nil {
		return
	}
	defer dst.Close()
	_, _ = io.Copy(dst, src)
}

// RemoveSidecars deletes images sitting next to an audio file.
func RemoveSidecars(audioPath string) {
	for _, p := range SidecarPaths(audioPath) {
		_ = os.Remove(p)
	}
}

// TitleFromName drops a leading track number and our trailing " [id]" marker.
func TitleFromName(name string) string {
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	if len(base) > 3 && strings.ContainsAny(base[:1], "0123456789") {
		trimmed := strings.TrimLeft(base, "0123456789")
		trimmed = strings.TrimLeft(trimmed, " ._-")
		if trimmed != "" {
			base = trimmed
		}
	}
	if i := strings.LastIndex(base, " ["); i > 0 && strings.HasSuffix(base, "]") {
		base = base[:i]
	}
	base = strings.TrimSpace(base)
	if base == "" {
		return "Unknown"
	}
	return base
}

var (
	dottedTitlePrefix = regexp.MustCompile(`^(\d{1,3})[.、．]\s*(\S.*)$`)
	spacedTitlePrefix = regexp.MustCompile(`^(\d{1,3})\s+(\S.*)$`)
)

// SplitTrackTitle separates a leading track number from a title tag. Some
// rips store "01.七里香" or "01 七里香" as the title while the real number is
// kept as a separate tag. Numbers followed by a dot are always treated as a
// prefix; a space separated number only when it matches trackNo and is either
// zero-padded or followed by a non-ASCII title. That keeps titles such as
// "7 Years" or "25 Minutes" intact.
func SplitTrackTitle(title string, trackNo int) (int, string) {
	if m := dottedTitlePrefix.FindStringSubmatch(title); m != nil {
		if rest := m[2]; rest[0] < '0' || rest[0] > '9' {
			n, _ := strconv.Atoi(m[1])
			return n, rest
		}
	}
	if m := spacedTitlePrefix.FindStringSubmatch(title); m != nil {
		n, _ := strconv.Atoi(m[1])
		rest := m[2]
		if trackNo > 0 && n == trackNo && (title[0] == '0' || rest[0] >= utf8.RuneSelf) {
			return n, rest
		}
	}
	return 0, title
}

// TrackNoFromName returns the leading track number in a filename, or 0.
func TrackNoFromName(name string) int {
	return LeadingInt(filepath.Base(name))
}

// LeadingInt parses the leading decimal digits of s, returning 0 if none.
func LeadingInt(s string) int {
	digits := ""
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits += string(r)
			continue
		}
		break
	}
	if digits == "" {
		return 0
	}
	n, _ := strconv.Atoi(digits)
	return n
}
