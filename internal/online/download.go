package online

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/disk"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// probeSeconds returns the duration ffprobe reports for a media file.
func probeSeconds(ctx context.Context, path string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error",
		"-show_entries", "format=duration", "-of", "default=nw=1:nk=1", path).Output()
	if err != nil {
		return 0, err
	}
	got, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return 0, err
	}
	return got, nil
}

// looksTruncated reports whether a downloaded file is so much shorter than the
// duration the source advertised that it is almost certainly a trial clip.
// A few seconds of drift (intros, fades, remasters) must not trip the check.
func looksTruncated(actual, expected float64) bool {
	return expected > 0 && actual > 0 && actual < expected*0.75 && expected-actual > 30
}

// convertImage turns a downloaded webp/png thumbnail into a jpg cover.
func convertImage(ctx context.Context, src, dst string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-y", "-i", src,
		"-frames:v", "1", "-q:v", "2", dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v %s", err, textutil.FirstLine(string(out)))
	}
	return nil
}

func (s *Service) DownloadTasks() []map[string]string {
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	out := []map[string]string{}
	for key, job := range s.jobs {
		dir, done := job.snapshot()
		if done {
			continue
		}
		state := "等待中"
		if dir != "" {
			state = "下载中"
		}
		out = append(out, map[string]string{"ref": key, "state": state})
	}
	return out
}

// EnsureDownload starts a download once and returns the job. The file lands in
// the library under "<Artist>/<Title> [<id>].<ext>"; the scanner recovers the
// source and id from the name.
func (s *Service) EnsureDownload(prefix, id string) *downloadJob {
	return s.startDownload(prefix, id)
}

// Explicit favourites, playlist additions and admin downloads share the queue
// and disk floor.
func (s *Service) startDownload(prefix, id string) *downloadJob {
	key := prefix + ":" + id
	s.dlMu.Lock()
	if job, ok := s.jobs[key]; ok {
		s.dlMu.Unlock()
		return job
	}
	// Below the configured floor: play without persisting. Serve falls back to
	// proxying the source URL (or a stream pipe), which writes nothing.
	if s.diskLow() {
		s.dlMu.Unlock()
		return nil
	}
	job := newDownloadJob()
	s.jobs[key] = job
	s.dlMu.Unlock()

	go func() {
		// Queue behind the concurrency limit, then release the slot when done.
		s.dlSem <- struct{}{}
		defer func() { <-s.dlSem }()

		path, err := s.download(prefix, id, job)
		job.setResult(path, err)
		close(job.done)

		if err != nil {
			s.log.Warn("download failed", "source", prefix, "id", id, "err", err)
		}

		s.dlMu.Lock()
		delete(s.jobs, key)
		s.dlMu.Unlock()
	}()
	return job
}

// Download fetches one reference into the library and waits for it to be
// indexed, so an admin action or a script can use the resulting track id.
func (s *Service) Download(ctx context.Context, ref string) (*store.Track, error) {
	prefix, id, ok := s.ParseRef(ref)
	if !ok || prefix == HintPrefix {
		return nil, fmt.Errorf("无法识别的引用: %s", ref)
	}
	job := s.EnsureDownload(prefix, id)
	if job == nil {
		return nil, errors.New("无法开始下载，请检查音源及磁盘空间")
	}
	select {
	case <-job.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if _, err := job.result(); err != nil {
		return nil, err
	}
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return nil, errors.New("未知音源")
	}
	t, err := s.store.TrackByOrigin(ctx, src.Def().Name, id)
	if err != nil {
		return nil, fmt.Errorf("文件已下载但还没有入库: %w", err)
	}
	return t, nil
}

// diskLow reports whether the library filesystem is below MinFreeSpace. On a
// stat error it fails open: refusing every download on a transient error would
// be worse than trying.
func (s *Service) diskLow() bool {
	if s.minFree <= 0 {
		return false
	}
	// Statfs needs an existing path; the library is normally there, but create
	// it on a fresh install so the check still works.
	if err := os.MkdirAll(s.libraryDir, 0o755); err != nil {
		s.log.Warn("disk free check failed", "err", err)
		return false
	}
	free, _, err := disk.Free(s.libraryDir)
	if err != nil {
		s.log.Warn("disk free check failed", "err", err)
		return false
	}
	if free < s.minFree {
		s.log.Warn("download skipped, free space below minimum", "free", free, "min", s.minFree)
		return true
	}
	return false
}

func (s *Service) download(prefix, id string, job *downloadJob) (string, error) {
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return "", fmt.Errorf("unknown source")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	started := time.Now()
	meta, err := s.Meta(ctx, prefix, id)
	if err != nil {
		return "", err
	}

	// Downloads no longer wait for the model. The track is stored with the
	// rule-based name and marked uncleaned; the cleaner fixes it later.
	artist, title := Cleanup(meta.Title, meta.Uploader)
	album, year := "", 0
	artist = libraryfs.SanitizeSegment(defaultIfBlank(artist, "Unknown"))
	if artist == "" {
		artist = "Unknown"
	}
	title = libraryfs.SanitizeSegment(defaultIfBlank(title, id))
	if title == "" {
		title = id
	}

	// Already indexed (formal or staged)? Serve the existing file.
	if t, err := s.store.TrackByOrigin(ctx, src.Def().Name, id); err == nil && t.FilePath != "" {
		return filepath.Join(s.libraryDir, filepath.FromSlash(t.FilePath)), nil
	}
	// A URL id is not a valid path component. Use a reversible token for the
	// staging directory and filename; the database keeps the real origin.
	fileID := libraryfs.FileID(id)
	artistDir := filepath.Join(s.libraryDir, artist)
	if existing := findDownloaded(artistDir, fileID); existing != "" {
		return existing, nil
	}

	// Download into a hidden area inside the library. The normal scan skips it,
	// so it can never index a half-written file; download() indexes the finished
	// file explicitly right after tagging it.
	incoming := libraryfs.StagingDir(s.libraryDir, prefix, fileID)
	if err := os.RemoveAll(incoming); err != nil {
		return "", err
	}
	if err := os.MkdirAll(incoming, 0o755); err != nil {
		return "", err
	}
	job.setDir(incoming)

	if err := src.Download(ctx, id, incoming); err != nil {
		_ = os.RemoveAll(incoming)
		return "", err
	}

	produced, thumb := "", ""
	if entries, err := os.ReadDir(incoming); err == nil {
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			name := e.Name()
			switch {
			case media.IsAudio(name):
				produced = filepath.Join(incoming, name)
			case media.IsImage(name):
				// Prefer the converted .jpg over a leftover .webp.
				if thumb == "" || strings.EqualFold(filepath.Ext(name), ".jpg") {
					thumb = filepath.Join(incoming, name)
				}
			}
		}
	}
	if produced == "" {
		_ = os.RemoveAll(incoming)
		return "", fmt.Errorf("download produced no file")
	}

	// Prefer a better cover URL from the source when available.
	if u, err := src.Artwork(ctx, id); err == nil && u != "" {
		art := filepath.Join(incoming, "albumart.jpg")
		client := s.httpClientForSource(ctx, src.Def().Name, 30*time.Second)
		if err := fetchImageWithClient(ctx, u, art, client); err == nil {
			if thumb != "" && thumb != art {
				_ = os.Remove(thumb)
			}
			thumb = art
		}
	}
	// HTTP plugins may only expose a thumbnail endpoint instead of a cover URL.
	if thumb == "" && src.Def().Plugin {
		base := filepath.Join(incoming, "cover")
		if err := src.FetchThumbnail(ctx, id, base); err == nil {
			for _, ext := range []string{".jpg", ".png", ".webp"} {
				if _, statErr := os.Stat(base + ext); statErr == nil {
					thumb = base + ext
					break
				}
			}
		}
	}

	// A source can hand back a truncated response instead of the full track.
	// The file is useless, so discard it with a message that points at the cause.
	if meta.Duration > 0 {
		if got, probeErr := probeSeconds(ctx, produced); probeErr == nil && looksTruncated(got, float64(meta.Duration)) {
			_ = os.RemoveAll(incoming)
			return "", fmt.Errorf("下载内容不完整(%.0f 秒,原曲 %d 秒),已丢弃", got, meta.Duration)
		}
	}

	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(produced)), ".")
	dest := filepath.Join(incoming, libraryfs.StagingAudioName(title, fileID, ext))
	if err := disk.MoveFile(produced, dest); err != nil {
		_ = os.RemoveAll(incoming)
		return "", err
	}
	// Keep the source thumbnail next to the audio; the scanner turns it into
	// the album cover.
	if thumb != "" {
		coverPath := libraryfs.SidecarCoverPath(dest)
		if strings.EqualFold(filepath.Ext(thumb), ".jpg") || strings.EqualFold(filepath.Ext(thumb), ".jpeg") {
			if err := disk.MoveFile(thumb, coverPath); err != nil {
				s.log.Warn("moving thumbnail", "id", id, "err", err)
			}
		} else if err := convertImage(ctx, thumb, coverPath); err != nil {
			s.log.Warn("converting thumbnail", "id", id, "err", err)
		}
	}
	if err := writeTags(ctx, dest, artist, title, album, year, false); err != nil {
		s.log.Warn("writing tags", "id", id, "err", err)
	}

	// The staged file is excluded from the normal scan, so index it here. It
	// appears in the library immediately and 整理曲库 moves it later.
	if libs, err := s.store.Libraries(ctx); err == nil && len(libs) > 0 {
		if rel, relErr := filepath.Rel(s.libraryDir, dest); relErr == nil {
			indexed, err := s.scanner.IndexFileOrigin(ctx, libs[0], dest, filepath.ToSlash(rel), ext,
				media.ContentType(dest), src.Def().Name, id)
			if err != nil {
				s.log.Warn("index staged track", "id", id, "err", err)
			} else {
				note := fmt.Sprintf("原始标题: %s\n原始艺人: %s", meta.Title, meta.Uploader)
				if desc := strings.TrimSpace(meta.Description); desc != "" {
					desc = strings.Join(strings.Fields(desc), " ")
					note += "\n原始简介: " + clampRunes(desc, 600)
				}
				note += "\n来源: " + src.PageURL(id)
				if err := s.store.SetTrackNoteIfEmpty(ctx, indexed.ID, clampRunes(note, 2000)); err != nil {
					s.log.Warn("save track note", "id", id, "err", err)
				}
				s.notifySourceStored(src, id)
				s.applyLyrics(src, id, indexed)
			}
		}
	}

	s.log.Info("downloaded", "source", src.Def().Name, "id", id, "file", dest,
		"artist", artist, "title", title, "elapsed", time.Since(started).Round(time.Millisecond))
	return dest, nil
}

// notifySourceStored tells the plugin that the track is now persisted in the
// library. Delivery is best-effort: failures are retried once on the next
// request to the same plugin, and success suppresses future notifications.
func (s *Service) notifySourceStored(src Source, id string) {
	n, ok := src.(StoredNotifier)
	if !ok {
		return
	}
	source := src.Def().Name
	if s.isStoredDone(source, id) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := n.NotifyStored(ctx, id); err != nil {
		s.markStoredPending(source, id)
		s.log.Warn("notify source stored failed", "source", source, "id", id, "err", textutil.FirstLine(err.Error()))
		return
	}
	s.markStoredDone(source, id)
}

func (s *Service) pendingStoredIDs(source string) []string {
	s.storedMu.Lock()
	defer s.storedMu.Unlock()
	prefix := source + "\x00"
	var out []string
	for key := range s.storedPending {
		if strings.HasPrefix(key, prefix) {
			out = append(out, strings.TrimPrefix(key, prefix))
		}
	}
	return out
}

func (s *Service) isStoredDone(source, id string) bool {
	s.storedMu.Lock()
	defer s.storedMu.Unlock()
	return s.storedDone[source+"\x00"+id]
}

func (s *Service) markStoredPending(source, id string) {
	s.storedMu.Lock()
	defer s.storedMu.Unlock()
	if s.storedPending == nil {
		s.storedPending = map[string]bool{}
	}
	s.storedPending[source+"\x00"+id] = true
}

func (s *Service) markStoredDone(source, id string) {
	s.storedMu.Lock()
	defer s.storedMu.Unlock()
	key := source + "\x00" + id
	delete(s.storedPending, key)
	if s.storedDone == nil {
		s.storedDone = map[string]bool{}
	}
	s.storedDone[key] = true
}

// applyLyrics stores lyrics the source ships with the track and otherwise
// queues the track for the background matcher. It runs on its own context
// because the download context may be close to its deadline.
func (s *Service) applyLyrics(src Source, id string, t store.Track) {
	if s.lyrics == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if text, err := s.SourceLyrics(ctx, src.Def().Name, id); err == nil && strings.TrimSpace(text) != "" {
		if err := s.lyrics.Apply(ctx, t, lyric.Result{Source: src.Def().Name, RemoteID: id, Content: text}); err != nil {
			s.log.Warn("save source lyrics", "id", id, "err", err)
		} else {
			s.log.Info("saved source lyrics", "source", src.Def().Name, "id", id)
			return
		}
	}
	if err := s.lyrics.Enqueue(ctx, t.ID); err != nil {
		s.log.Warn("queue lyrics", "id", id, "err", err)
	}
}

// findDownloaded returns an existing file for id in dir, if any.
func findDownloaded(dir, id string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	needle := libraryfs.OriginSuffix(id) + "."
	for _, e := range entries {
		if !e.IsDir() && media.IsAudio(e.Name()) && strings.Contains(e.Name(), needle) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// needsRetry reports whether a failed download is worth repeating.
func needsRetry(stderr string, err error) bool {
	msg := stderr
	if err != nil {
		msg += " " + err.Error()
	}
	return strings.Contains(msg, "403") || strings.Contains(msg, "412")
}

// UpdateMetadata writes user-edited tags, reindexes the row and locks it so a
// later AI cleanup cannot overwrite the manual correction.
func (s *Service) UpdateMetadata(ctx context.Context, trackID, title, artist, album string, year int, options ...MetadataOptions) error {
	var opt MetadataOptions
	if len(options) > 0 {
		opt = options[0]
	}
	t, err := s.store.Track(ctx, trackID)
	if err != nil {
		return err
	}
	if t.Locked && !opt.IncludeLocked {
		return fmt.Errorf("track is locked")
	}
	if strings.TrimSpace(t.FilePath) == "" {
		return fmt.Errorf("track has no file")
	}
	path := filepath.Join(s.libraryDir, filepath.FromSlash(t.FilePath))
	var extra []string
	if opt.AlbumArtist != "" {
		extra = append(extra, "album_artist="+opt.AlbumArtist)
	}
	if err := writeTags(ctx, path, artist, title, album, year, true, extra...); err != nil {
		return err
	}
	if _, err := s.reindex(ctx, *t); err != nil {
		return err
	}
	return s.store.SetTrackLocked(ctx, trackID, true)
}

// MetadataOptions lets a confirmed batch edit keep a track locked throughout
// the operation, including interruptions between the file write and reindex.
type MetadataOptions struct {
	AlbumArtist   string
	IncludeLocked bool
}

// writeTags remuxes the file with artist/title/album/date. clearMissing removes
// old album/date values when the new value is empty.
func writeTags(ctx context.Context, path, artist, title, album string, year int, clearMissing bool, extra ...string) error {
	ext := filepath.Ext(path)
	tmp := strings.TrimSuffix(path, ext) + ".tag" + ext
	args := []string{"-v", "error", "-y", "-i", path, "-c", "copy",
		"-metadata", "artist=" + artist,
		"-metadata", "title=" + title,
	}
	if album != "" || clearMissing {
		args = append(args, "-metadata", "album="+album)
	}
	hasDate := false
	for _, tag := range extra {
		if strings.HasPrefix(tag, "date=") {
			hasDate = true
		}
		args = append(args, "-metadata", tag)
	}
	if !hasDate && (year > 0 || clearMissing) {
		date := ""
		if year > 0 {
			date = strconv.Itoa(year)
		}
		args = append(args, "-metadata", "date="+date)
	}
	switch strings.ToLower(ext) {
	case ".m4a", ".mp4", ".mov", ".m4b":
		// Move the moov atom to the front for reliable progressive/range playback.
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, tmp)

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("%v %s", err, textutil.FirstLine(string(out)))
	}
	return os.Rename(tmp, path)
}

func defaultIfBlank(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
