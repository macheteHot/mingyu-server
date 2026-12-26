package online

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

// Seams for tests; production uses ffmpeg and ffprobe from PATH.
var (
	ffprobeBin = "ffprobe"
	ffmpegBin  = "ffmpeg"
)

const (
	userAgent                = "MingyuServer/1.0"
	playbackCacheTTL         = 24 * time.Hour
	playbackCacheMaxBytes    = int64(2 << 30) // 2 GiB
	playbackCacheCleanPeriod = 30 * time.Minute
)

type playbackCacheJob struct {
	done chan struct{}
	path string
	err  error
}

type playbackPrepareJob struct {
	done chan struct{}
	err  error
}

type playbackFile struct {
	path        string
	contentType string
}

// playbackCacheKey isolates cache directories by source and opaque track id.
func playbackCacheKey(source, id string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + id))
	return hex.EncodeToString(sum[:])
}

// findCacheAudio returns the original file written by source.stream. Prepared
// derivative files are also media files and must never be mistaken for raw.
func findCacheAudio(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "audio.") && media.IsAudio(e.Name()) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func touchCacheDir(dir string) {
	now := time.Now()
	_ = os.Chtimes(dir, now, now)
}

// ensureCachedRaw downloads the plugin's source.stream bytes into a temporary
// playback cache directory (outside the library). Concurrent requests for the
// same source/id share one download job.
func (s *Service) ensureCachedRaw(ctx context.Context, prefix, id string) (string, error) {
	if !s.Enabled() {
		return "", errors.New("sources disabled")
	}
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return "", errors.New("unknown source")
	}
	key := playbackCacheKey(src.Def().Name, id)
	dir := filepath.Join(s.cacheDir, "playback", key)
	if p := findCacheAudio(dir); p != "" {
		touchCacheDir(dir)
		return p, nil
	}
	s.cacheMu.Lock()
	if job, ok := s.cacheJobs[key]; ok {
		s.cacheMu.Unlock()
		select {
		case <-job.done:
			if job.err == nil {
				touchCacheDir(dir)
			}
			return job.path, job.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if s.cacheJobs == nil {
		s.cacheJobs = map[string]*playbackCacheJob{}
	}
	job := &playbackCacheJob{done: make(chan struct{})}
	s.cacheJobs[key] = job
	s.cacheMu.Unlock()

	go func() {
		jobCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		tmp := dir + ".tmp"
		_ = os.RemoveAll(tmp)
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			job.err = err
			s.finishCacheJob(key, job)
			return
		}
		if err := src.Download(jobCtx, id, tmp); err != nil {
			_ = os.RemoveAll(tmp)
			job.err = err
			s.finishCacheJob(key, job)
			return
		}
		produced := findCacheAudio(tmp)
		if produced == "" {
			_ = os.RemoveAll(tmp)
			job.err = errors.New("source.stream produced no audio file")
			s.finishCacheJob(key, job)
			return
		}
		_ = os.RemoveAll(dir)
		if err := os.Rename(tmp, dir); err != nil {
			_ = os.RemoveAll(tmp)
			job.err = err
			s.finishCacheJob(key, job)
			return
		}
		job.path = filepath.Join(dir, filepath.Base(produced))
		touchCacheDir(dir)
		s.finishCacheJob(key, job)
	}()

	select {
	case <-job.done:
		if job.err == nil {
			touchCacheDir(dir)
		}
		return job.path, job.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *Service) finishCacheJob(key string, job *playbackCacheJob) {
	s.cacheMu.Lock()
	if s.cacheJobs[key] == job {
		delete(s.cacheJobs, key)
	}
	s.cacheMu.Unlock()
	close(job.done)
}

// dropCachedRaw discards a cached original that turned out to be unusable, so
// a later attempt does not reuse the same corrupt or truncated bytes.
func (s *Service) dropCachedRaw(prefix, id string) {
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return
	}
	key := playbackCacheKey(src.Def().Name, id)
	_ = os.RemoveAll(filepath.Join(s.cacheDir, "playback", key))
}

type probedMedia struct {
	codec   string
	format  string
	bitRate int // kbps
}

func probeCachedMedia(ctx context.Context, path string) (probedMedia, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffprobeBin, "-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name,bit_rate:format=format_name,bit_rate",
		"-of", "default=nw=1", path).Output()
	if err != nil {
		return probedMedia{}, err
	}
	var info probedMedia
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "codec_name":
			info.codec = strings.ToLower(strings.TrimSpace(value))
		case "format_name":
			info.format = strings.ToLower(strings.TrimSpace(value))
		case "bit_rate":
			if info.bitRate == 0 {
				if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n > 0 {
					info.bitRate = (n + 500) / 1000
				}
			}
		}
	}
	if info.codec == "" {
		return probedMedia{}, errors.New("no audio stream found")
	}
	return info, nil
}

// isFaststart reports whether the first moov atom precedes mdat in an MP4-like
// container, which is required for immediate progressive/range playback.
func isFaststart(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	moov, mdat := int64(-1), int64(-1)
	var offset int64
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(f, hdr[:]); err != nil {
			break
		}
		size := int64(uint32(hdr[0])<<24 | uint32(hdr[1])<<16 | uint32(hdr[2])<<8 | uint32(hdr[3]))
		typ := string(hdr[4:8])
		if size == 1 {
			var ext [8]byte
			if _, err := io.ReadFull(f, ext[:]); err != nil {
				break
			}
			size = int64(uint64(ext[0])<<56 | uint64(ext[1])<<48 | uint64(ext[2])<<40 | uint64(ext[3])<<32 |
				uint64(ext[4])<<24 | uint64(ext[5])<<16 | uint64(ext[6])<<8 | uint64(ext[7]))
		}
		if typ == "moov" && moov < 0 {
			moov = offset
		}
		if typ == "mdat" && mdat < 0 {
			mdat = offset
		}
		if size < 8 {
			break
		}
		next := offset + size
		if _, err := f.Seek(next, io.SeekStart); err != nil {
			break
		}
		offset = next
	}
	return moov >= 0 && (mdat < 0 || moov < mdat)
}

func runFFmpeg(ctx context.Context, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpegBin, append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return err
		}
		return fmt.Errorf("%v: %s", err, msg)
	}
	return nil
}

// tempAudioPath keeps the target extension at the end so ffmpeg can infer the
// muxer from the filename while still writing atomically next to the result.
func tempAudioPath(dest string) string {
	ext := filepath.Ext(dest)
	return strings.TrimSuffix(dest, ext) + ".tmp" + ext
}

type playbackSpec struct {
	ext         string
	contentType string
	args        []string
	bitRate     int
}

func makePlaybackSpec(format string, bitRate int, srcPath string) (playbackSpec, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if bitRate <= 0 {
		switch format {
		case "mp3":
			bitRate = 192
		case "aac":
			bitRate = 128
		case "opus":
			bitRate = 96
		}
	}
	if bitRate > 512 {
		bitRate = 512
	}
	rate := fmt.Sprintf("%dk", bitRate)
	switch format {
	case "mp3":
		return playbackSpec{ext: "mp3", contentType: "audio/mpeg", bitRate: bitRate,
			args: []string{"-c:a", "libmp3lame", "-b:a", rate, "-f", "mp3"}}, nil
	case "aac":
		return playbackSpec{ext: "aac", contentType: "audio/aac", bitRate: bitRate,
			args: []string{"-c:a", "aac", "-b:a", rate, "-f", "adts"}}, nil
	case "opus":
		return playbackSpec{ext: "ogg", contentType: "audio/ogg", bitRate: bitRate,
			args: []string{"-c:a", "libopus", "-b:a", rate, "-f", "ogg"}}, nil
	case "flac":
		args := []string{"-c:a", "flac"}
		switch strings.ToLower(filepath.Ext(srcPath)) {
		case ".dsf", ".dff":
			args = append(args, "-ar", "88200", "-sample_fmt", "s32")
		}
		args = append(args, "-f", "flac")
		return playbackSpec{ext: "flac", contentType: "audio/flac", args: args}, nil
	case "wav":
		return playbackSpec{ext: "wav", contentType: "audio/wav",
			args: []string{"-c:a", "pcm_s16le", "-f", "wav"}}, nil
	}
	return playbackSpec{}, fmt.Errorf("unsupported format %q", format)
}

// prepareCached runs one ffmpeg derivative job per destination file. The job
// uses a background context, so a cancelled request does not discard work that
// another request can reuse.
func (s *Service) prepareCached(ctx context.Context, dir, name string, args []string) (string, error) {
	dest := filepath.Join(dir, name)
	if st, err := os.Stat(dest); err == nil && !st.IsDir() {
		touchCacheDir(dir)
		return dest, nil
	}
	s.cacheMu.Lock()
	if s.prepareJobs == nil {
		s.prepareJobs = map[string]*playbackPrepareJob{}
	}
	if job, ok := s.prepareJobs[dest]; ok {
		s.cacheMu.Unlock()
		select {
		case <-job.done:
			if job.err == nil {
				touchCacheDir(dir)
			}
			return dest, job.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	job := &playbackPrepareJob{done: make(chan struct{})}
	s.prepareJobs[dest] = job
	s.cacheMu.Unlock()

	go func() {
		jobCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		tmp := tempAudioPath(dest)
		_ = os.Remove(tmp)
		err := runFFmpeg(jobCtx, append(args, tmp)...)
		if err == nil {
			err = os.Rename(tmp, dest)
		}
		if err != nil {
			_ = os.Remove(tmp)
		} else {
			touchCacheDir(dir)
		}
		job.err = err
		s.cacheMu.Lock()
		if s.prepareJobs[dest] == job {
			delete(s.prepareJobs, dest)
		}
		s.cacheMu.Unlock()
		close(job.done)
	}()

	select {
	case <-job.done:
		if job.err == nil {
			touchCacheDir(dir)
		}
		return dest, job.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// playbackSuffix prefers the container ffprobe detected over the filename
// extension guessed from Content-Type, so a mislabelled stream (for example
// MP3 bytes in audio/mp4) is still identified correctly.
func playbackSuffix(ext, format string) string {
	format = strings.ToLower(strings.TrimSpace(format))
	switch {
	case strings.Contains(format, "mp4"), strings.Contains(format, "mov"):
		return "m4a"
	case strings.Contains(format, "webm"), strings.Contains(format, "matroska"):
		return "webm"
	case strings.Contains(format, "mp3"):
		return "mp3"
	case strings.Contains(format, "flac"):
		return "flac"
	case strings.Contains(format, "ogg"):
		return "ogg"
	case strings.Contains(format, "wav"):
		return "wav"
	case strings.Contains(format, "aac"):
		return "aac"
	}
	return ext
}

func playbackContentType(format, path string) string {
	format = strings.ToLower(strings.TrimSpace(format))
	switch {
	case strings.Contains(format, "mp4"), strings.Contains(format, "mov"):
		return "audio/mp4"
	case strings.Contains(format, "webm"), strings.Contains(format, "matroska"):
		return "audio/webm"
	case strings.Contains(format, "mp3"):
		return "audio/mpeg"
	case strings.Contains(format, "flac"):
		return "audio/flac"
	case strings.Contains(format, "ogg"):
		return "audio/ogg"
	case strings.Contains(format, "wav"):
		return "audio/wav"
	case strings.Contains(format, "aac"):
		return "audio/aac"
	}
	return media.ContentType(path)
}

// ensurePlayable returns the cached file the client should hear. The raw
// source.stream bytes stay untouched; faststart remuxes and codec/container
// conversions are derived playback files in the same cache entry.
func (s *Service) ensurePlayable(ctx context.Context, prefix, id, requestedFormat, requestedBitRate string) (playbackFile, error) {
	raw, err := s.ensureCachedRaw(ctx, prefix, id)
	if err != nil {
		return playbackFile{}, err
	}
	info, err := probeCachedMedia(ctx, raw)
	if err != nil {
		// Without probe data, serve the original bytes rather than refusing
		// playback; the previous proxy behaviour was passthrough as well.
		return playbackFile{path: raw, contentType: media.ContentType(raw)}, nil
	}
	dir := filepath.Dir(raw)
	rawExt := strings.ToLower(strings.TrimPrefix(filepath.Ext(raw), "."))
	ext := playbackSuffix(rawExt, info.format)
	playable := media.BrowserPlayable(ext) && media.PlayableCodec(info.codec)
	reqFormat := strings.ToLower(strings.TrimSpace(requestedFormat))
	reqRate, _ := strconv.Atoi(strings.TrimSpace(requestedBitRate))
	if !playable && (reqFormat == "" || reqFormat == "raw" || reqFormat == ext) {
		if reqRate > 0 {
			reqFormat = "mp3"
		} else {
			reqFormat = "flac"
		}
	}
	format, bitRate, needsTranscode := transcode.Plan(ext, info.codec, info.bitRate, reqFormat, requestedBitRate)
	if !playable && (!needsTranscode || format == "" || format == "raw") {
		if reqRate > 0 || bitRate > 0 {
			format, bitRate = "mp3", reqRate
		} else {
			format, bitRate = "flac", 0
		}
		needsTranscode = true
	}
	if needsTranscode {
		sp, err := makePlaybackSpec(format, bitRate, raw)
		if err != nil {
			return playbackFile{}, err
		}
		name := fmt.Sprintf("play.%s.%d.%s", strings.ToLower(format), sp.bitRate, sp.ext)
		args := append([]string{"-i", raw, "-vn", "-map", "0:a:0"}, sp.args...)
		dest, err := s.prepareCached(ctx, dir, name, args)
		if err != nil {
			return playbackFile{}, err
		}
		return playbackFile{path: dest, contentType: sp.contentType}, nil
	}
	mp4Like := ext == "m4a" || ext == "mp4" || ext == "mov" || ext == "m4b" || strings.Contains(info.format, "mp4")
	if mp4Like && !isFaststart(raw) {
		args := []string{"-i", raw, "-vn", "-map", "0:a:0", "-c", "copy", "-movflags", "+faststart", "-f", "mp4"}
		dest, err := s.prepareCached(ctx, dir, "play.faststart.m4a", args)
		if err != nil {
			return playbackFile{}, err
		}
		return playbackFile{path: dest, contentType: "audio/mp4"}, nil
	}
	return playbackFile{path: raw, contentType: playbackContentType(info.format, raw)}, nil
}

func (s *Service) serveCachedFile(w http.ResponseWriter, r *http.Request, path, contentType string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if contentType == "" {
		contentType = media.ContentType(path)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", contentType)
	}
	return media.ServeFile(w, r, f, filepath.Base(path), contentType)
}

// Serve streams a cached temporary copy of a source track. It never writes to
// the library. The core owns probing, remuxing, transcoding and Range/Seek.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, prefix, id string) error {
	f, err := s.ensurePlayable(r.Context(), prefix, id,
		r.URL.Query().Get("format"), r.URL.Query().Get("maxBitRate"))
	if err != nil {
		return err
	}
	return s.serveCachedFile(w, r, f.path, f.contentType)
}

// RunPlaybackCache periodically removes expired or oversized temporary
// playback cache entries. Only the core manages cache lifetime.
func (s *Service) RunPlaybackCache(ctx context.Context) {
	s.cleanupPlaybackCache()
	ticker := time.NewTicker(playbackCacheCleanPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.cleanupPlaybackCache()
		}
	}
}

func (s *Service) cleanupPlaybackCache() {
	base := filepath.Join(s.cacheDir, "playback")
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	type item struct {
		path string
		at   time.Time
		size int64
	}
	now := time.Now()
	var keep []item
	var total int64
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(base, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		if strings.HasSuffix(e.Name(), ".tmp") {
			// Active download/prepare temp dirs are not counted or evicted;
			// only stale leftovers from an interrupted process are removed.
			if now.Sub(info.ModTime()) > playbackCacheTTL {
				_ = os.RemoveAll(dir)
			}
			continue
		}
		var size int64
		if fs, err := os.ReadDir(dir); err == nil {
			for _, f := range fs {
				if fi, err := f.Info(); err == nil {
					size += fi.Size()
				}
			}
		}
		if now.Sub(info.ModTime()) > playbackCacheTTL {
			_ = os.RemoveAll(dir)
			continue
		}
		keep = append(keep, item{path: dir, at: info.ModTime(), size: size})
		total += size
	}
	if total <= playbackCacheMaxBytes {
		return
	}
	// Evict oldest directories until under the cap.
	for i := 0; i < len(keep) && total > playbackCacheMaxBytes; i++ {
		oldest := i
		for j := i + 1; j < len(keep); j++ {
			if keep[j].at.Before(keep[oldest].at) {
				oldest = j
			}
		}
		keep[i], keep[oldest] = keep[oldest], keep[i]
		_ = os.RemoveAll(keep[i].path)
		total -= keep[i].size
	}
}
