package scanner

import (
	"bytes"
	"context"
	"crypto/sha1"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// ensureCovers keeps one JPEG per album in the app data folder. A real cover
// is never replaced; the generated placeholder is, so adding cover.jpg to an
// album folder (or uploading one) takes effect on the next scan.
func (s *Scanner) ensureCovers(ctx context.Context, albumFiles map[string]string) {
	if err := os.MkdirAll(s.coversDir, 0o755); err != nil {
		return
	}
	for albumID, file := range albumFiles {
		jpgPath := libraryfs.CoverPath(s.coversDir, albumID)
		kind := ""
		if s.store != nil {
			kind = s.store.AlbumCoverKind(ctx, albumID)
		}
		cached := false
		if st, err := os.Stat(jpgPath); err == nil && st.Size() > 0 {
			cached = true
			if kind == "" {
				kind = coverKindOf(jpgPath, albumID)
				s.setCoverKind(ctx, albumID, kind)
			}
		}
		// Only a placeholder may be improved; uploads and real artwork win.
		if kind != "" && kind != store.CoverPlaceholder {
			continue
		}
		if s.copySidecarCover(ctx, file, jpgPath) {
			s.setCoverKind(ctx, albumID, store.CoverFile)
			continue
		}
		if s.copyDirCover(file, jpgPath, albumID) {
			s.setCoverKind(ctx, albumID, store.CoverDir)
			continue
		}
		if s.extractEmbedded(ctx, file, jpgPath) {
			s.setCoverKind(ctx, albumID, store.CoverEmbedded)
			continue
		}
		if !cached {
			if err := writePlaceholder(jpgPath, albumID); err == nil {
				s.setCoverKind(ctx, albumID, store.CoverPlaceholder)
			}
			continue
		}
		s.setCoverKind(ctx, albumID, store.CoverPlaceholder)
	}
}

func (s *Scanner) setCoverKind(ctx context.Context, albumID, kind string) {
	if s.store == nil || kind == "" {
		return
	}
	if err := s.store.SetAlbumCoverKind(ctx, albumID, kind); err != nil {
		s.log.Warn("cover kind", "album", albumID, "kind", kind, "err", err)
	}
}

// ClassifyCovers records which cached covers are placeholders. Rows written
// before cover_kind existed carry no marker, so this runs once per start.
func (s *Scanner) ClassifyCovers(ctx context.Context) {
	classified := 0
	for {
		if ctx.Err() != nil {
			return
		}
		ids, err := s.store.AlbumsWithUnknownCoverKind(ctx, 200)
		if err != nil {
			s.log.Warn("cover classify", "err", err)
			return
		}
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			if err := s.store.SetAlbumCoverKind(ctx, id, coverKindOf(libraryfs.CoverPath(s.coversDir, id), id)); err != nil {
				s.log.Warn("cover classify", "album", id, "err", err)
				return
			}
			classified++
		}
	}
	repaired := 0
	if ids, err := s.store.AlbumsWithPlaceholderCoverKinds(ctx); err == nil {
		for _, id := range ids {
			path := libraryfs.CoverPath(s.coversDir, id)
			st, err := os.Stat(path)
			if err != nil || st.Size() == 0 || isPlaceholderCover(path, id) {
				continue
			}
			if err := s.store.SetAlbumCoverKind(ctx, id, store.CoverReal); err != nil {
				s.log.Warn("cover repair", "album", id, "err", err)
				continue
			}
			repaired++
		}
	} else {
		s.log.Warn("cover repair", "err", err)
	}
	if classified > 0 {
		s.log.Info("covers classified", "albums", classified)
	}
	if repaired > 0 {
		s.log.Info("covers repaired", "albums", repaired)
	}
}

// coverKindOf decides whether a cached cover is the generated placeholder. A
// missing file counts as a placeholder so the next scan rebuilds it.
func coverKindOf(path, albumID string) string {
	if isPlaceholderCover(path, albumID) {
		return store.CoverPlaceholder
	}
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return store.CoverPlaceholder
	}
	return store.CoverReal
}

// copySidecarCover uses "Title [id].jpg" written by the downloader.
func (s *Scanner) copySidecarCover(ctx context.Context, file, dest string) bool {
	for _, src := range libraryfs.SidecarPaths(file) {
		st, err := os.Stat(src)
		if err != nil || st.Size() == 0 {
			continue
		}
		switch strings.ToLower(filepath.Ext(src)) {
		case ".jpg", ".jpeg":
			data, err := os.ReadFile(src)
			if err == nil && os.WriteFile(dest, data, 0o644) == nil {
				return true
			}
		default:
			if s.convertCover(ctx, src, dest) {
				return true
			}
		}
	}
	return false
}

func (s *Scanner) convertCover(ctx context.Context, src, dest string) bool {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-y", "-i", src,
		"-frames:v", "1", "-q:v", "2", dest)
	if err := cmd.Run(); err != nil {
		return false
	}
	st, err := os.Stat(dest)
	return err == nil && st.Size() > 0
}

func (s *Scanner) copyDirCover(file, dest, albumID string) bool {
	dir := filepath.Dir(file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	// The organizer used to copy the placeholder into the album folder; do not
	// treat that gradient as real artwork.
	placeholder, _ := placeholderJPEG(albumID)
	// Windows rips often ship Folder.jpg with a capital F; compare names
	// case-insensitively so that artwork is not replaced by a placeholder.
	for _, name := range libraryfs.DirCoverNames {
		for _, entry := range entries {
			if entry.IsDir() || !strings.EqualFold(entry.Name(), name) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil || len(data) == 0 {
				continue
			}
			if len(placeholder) > 0 && bytes.Equal(data, placeholder) {
				continue
			}
			return os.WriteFile(dest, data, 0o644) == nil
		}
	}
	return false
}

func (s *Scanner) extractEmbedded(ctx context.Context, file, dest string) bool {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-y", "-i", file,
		"-an", "-map", "0:v:0", "-frames:v", "1", "-c:v", "mjpeg", dest)
	if err := cmd.Run(); err != nil {
		return false
	}
	st, err := os.Stat(dest)
	return err == nil && st.Size() > 0
}

// writePlaceholder makes a deterministic gradient so every album has artwork.
func writePlaceholder(dest, seed string) error {
	data, err := placeholderJPEG(seed)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

// placeholderJPEG renders the placeholder for one album. It is deterministic,
// so a cached file can be recognised by comparing bytes.
func placeholderJPEG(seed string) ([]byte, error) {
	sum := sha1.Sum([]byte(seed))
	top := color.RGBA{R: sum[0], G: sum[1], B: sum[2], A: 255}
	bottom := color.RGBA{R: sum[3], G: sum[4], B: sum[5], A: 255}

	const size = 300
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		t := float32(y) / float32(size-1)
		c := color.RGBA{
			R: uint8(float32(top.R)*(1-t) + float32(bottom.R)*t),
			G: uint8(float32(top.G)*(1-t) + float32(bottom.G)*t),
			B: uint8(float32(top.B)*(1-t) + float32(bottom.B)*t),
			A: 255,
		}
		for x := 0; x < size; x++ {
			img.SetRGBA(x, y, c)
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// isPlaceholderCover reports whether path holds the generated gradient for
// that album.
func isPlaceholderCover(path, seed string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	want, err := placeholderJPEG(seed)
	if err != nil {
		return false
	}
	return bytes.Equal(data, want)
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------
