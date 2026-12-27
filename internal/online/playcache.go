package online

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	done     chan struct{}
	progress chan struct{}
	path     string
	err      error

	stateMu     sync.Mutex
	tmpAudio    string
	contentType string
}

func (j *playbackCacheJob) setRawState(path, contentType string) {
	j.stateMu.Lock()
	j.tmpAudio = path
	j.contentType = contentType
	j.stateMu.Unlock()
}

func (j *playbackCacheJob) rawState() (string, string) {
	j.stateMu.Lock()
	defer j.stateMu.Unlock()
	return j.tmpAudio, j.contentType
}

func (j *playbackCacheJob) signalProgress() {
	if j.progress == nil {
		return
	}
	select {
	case j.progress <- struct{}{}:
	default:
	}
}

type playbackPrepareJob struct {
	done chan struct{}
	err  error
}

type remoteProbeEntry struct {
	info             probedMedia
	totalLength      int64
	contentType      string
	faststart        bool
	faststartChecked bool
	checkedAt        time.Time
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
	job := s.findOrStartRawCacheJob(src, id, key, dir)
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

// findOrStartRawCacheJob returns the shared playback-cache download job for
// one source track, starting it when none is running.
func (s *Service) findOrStartRawCacheJob(src *Chain, id, key, dir string) *playbackCacheJob {
	s.cacheMu.Lock()
	if job, ok := s.cacheJobs[key]; ok {
		s.cacheMu.Unlock()
		return job
	}
	if s.cacheJobs == nil {
		s.cacheJobs = map[string]*playbackCacheJob{}
	}
	job := &playbackCacheJob{done: make(chan struct{}), progress: make(chan struct{}, 1)}
	s.cacheJobs[key] = job
	s.cacheMu.Unlock()
	go s.runRawCacheJob(job, src, id, dir, key)
	return job
}

func (s *Service) runRawCacheJob(job *playbackCacheJob, src *Chain, id, dir, key string) {
	jobCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		job.err = err
		s.finishCacheJob(key, job)
		return
	}
	if src.hasStreamOpener() {
		resp, err := src.OpenStream(jobCtx, id, "")
		if err != nil {
			_ = os.RemoveAll(tmp)
			job.err = err
			s.finishCacheJob(key, job)
			return
		}
		defer resp.Body.Close()
		ext := audioExt(resp.Header.Get("Content-Type"), "")
		outPath := filepath.Join(tmp, "audio"+ext)
		f, err := os.Create(outPath)
		if err != nil {
			_ = os.RemoveAll(tmp)
			job.err = err
			s.finishCacheJob(key, job)
			return
		}
		job.setRawState(outPath, resp.Header.Get("Content-Type"))
		job.signalProgress()
		buf := make([]byte, 128*1024)
		for {
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := f.Write(buf[:n]); werr != nil {
					_ = f.Close()
					_ = os.RemoveAll(tmp)
					job.err = werr
					s.finishCacheJob(key, job)
					return
				}
				job.signalProgress()
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				_ = f.Close()
				_ = os.RemoveAll(tmp)
				job.err = readErr
				s.finishCacheJob(key, job)
				return
			}
		}
		if err := f.Close(); err != nil {
			_ = os.RemoveAll(tmp)
			job.err = err
			s.finishCacheJob(key, job)
			return
		}
	} else if err := src.Download(jobCtx, id, tmp); err != nil {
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
}

func (s *Service) finishCacheJob(key string, job *playbackCacheJob) {
	s.cacheMu.Lock()
	if s.cacheJobs[key] == job {
		delete(s.cacheJobs, key)
	}
	s.cacheMu.Unlock()
	close(job.done)
}

// PurgePlaybackCache removes the temporary playback cache for one source
// track. It is called after an uploaded library replacement so stale bytes
// cannot be served from the plugin cache.
func (s *Service) PurgePlaybackCache(source, id string) bool {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(source) == "" || strings.TrimSpace(id) == "" {
		return false
	}
	key := playbackCacheKey(strings.TrimSpace(source), strings.TrimSpace(id))
	dir := filepath.Join(s.cacheDir, "playback", key)
	_, err := os.Stat(dir)
	removed := err == nil
	_ = os.RemoveAll(dir)
	_ = os.RemoveAll(dir + ".tmp")
	s.remoteProbeMu.Lock()
	delete(s.remoteProbes, key)
	s.remoteProbeMu.Unlock()
	return removed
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
	return parseProbedMedia(string(out))
}

func probeRemoteMedia(ctx context.Context, in StreamInput) (probedMedia, error) {
	args := []string{"-v", "error"}
	args = append(args, streamInputArgs(in)...)
	args = append(args, "-select_streams", "a:0",
		"-show_entries", "stream=codec_name,bit_rate:format=format_name,bit_rate",
		"-of", "default=nw=1", in.URL)
	out, err := exec.CommandContext(ctx, ffprobeBin, args...).Output()
	if err != nil {
		return probedMedia{}, err
	}
	return parseProbedMedia(string(out))
}

func parseProbedMedia(output string) (probedMedia, error) {
	var info probedMedia
	for _, line := range strings.Split(output, "\n") {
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
	disableCache := s.transcoder != nil && s.transcoder.CacheDisabled()
	if !disableCache {
		if st, err := os.Stat(dest); err == nil && !st.IsDir() {
			touchCacheDir(dir)
			return dest, nil
		}
	}
	var job *playbackPrepareJob
	if !disableCache {
		s.cacheMu.Lock()
		if s.prepareJobs == nil {
			s.prepareJobs = map[string]*playbackPrepareJob{}
		}
		if existing, ok := s.prepareJobs[dest]; ok {
			s.cacheMu.Unlock()
			select {
			case <-existing.done:
				if existing.err == nil {
					touchCacheDir(dir)
				}
				return dest, existing.err
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		job = &playbackPrepareJob{done: make(chan struct{})}
		s.prepareJobs[dest] = job
		s.cacheMu.Unlock()
	} else {
		job = &playbackPrepareJob{done: make(chan struct{})}
	}

	go func() {
		jobCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		tmp := tempAudioPath(dest)
		if disableCache {
			ext := filepath.Ext(dest)
			tmp = fmt.Sprintf("%s.%d.tmp%s", strings.TrimSuffix(dest, ext), time.Now().UnixNano(), ext)
		}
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
		if !disableCache {
			s.cacheMu.Lock()
			if s.prepareJobs[dest] == job {
				delete(s.prepareJobs, dest)
			}
			s.cacheMu.Unlock()
		}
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

// playbackTranscodePlan is the shared playback decision for raw cached files
// and direct plugin inputs.
func playbackTranscodePlan(ext string, info probedMedia, requestedFormat, requestedBitRate string) (format string, bitRate int, needsTranscode bool) {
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
	format, bitRate, needsTranscode = transcode.Plan(ext, info.codec, info.bitRate, reqFormat, requestedBitRate)
	if !playable && (!needsTranscode || format == "" || format == "raw") {
		if reqRate > 0 || bitRate > 0 {
			format, bitRate = "mp3", reqRate
		} else {
			format, bitRate = "flac", 0
		}
		needsTranscode = true
	}
	return format, bitRate, needsTranscode
}

func playbackRequestParams(r *http.Request) (string, string) {
	return r.URL.Query().Get("format"), r.URL.Query().Get("maxBitRate")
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
	format, bitRate, needsTranscode := playbackTranscodePlan(ext, info, requestedFormat, requestedBitRate)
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
// When plugins expose Range-capable streams, cold playback is served directly
// (and transcoded through the shared local transcode cache) instead of waiting
// for a full raw download first.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, prefix, id string) error {
	if !s.Enabled() {
		return errors.New("sources disabled")
	}
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return errors.New("unknown source")
	}
	key := playbackCacheKey(src.Def().Name, id)
	dir := filepath.Join(s.cacheDir, "playback", key)
	if s.transcoder != nil {
		if raw := findCacheAudio(dir); raw != "" {
			touchCacheDir(dir)
			if handled, err := s.serveCachedRawViaTranscoder(w, r, src, prefix, id, key, raw); handled {
				return err
			} else if err != nil {
				s.log.Debug("cached plugin transcode fallback", "id", id, "err", err)
			}
		} else if handled, err := s.servePluginRemote(w, r, src, prefix, id, key, dir); handled {
			return err
		} else if err != nil {
			s.log.Debug("plugin remote playback fallback", "id", id, "err", err)
		}
	}
	f, err := s.ensurePlayable(r.Context(), prefix, id,
		r.URL.Query().Get("format"), r.URL.Query().Get("maxBitRate"))
	if err != nil {
		return err
	}
	return s.serveCachedFile(w, r, f.path, f.contentType)
}

func (s *Service) serveCachedRawViaTranscoder(w http.ResponseWriter, r *http.Request, src *Chain, prefix, id, key, raw string) (bool, error) {
	info, err := probeCachedMedia(r.Context(), raw)
	if err != nil {
		return false, nil
	}
	rawExt := strings.ToLower(strings.TrimPrefix(filepath.Ext(raw), "."))
	ext := playbackSuffix(rawExt, info.format)
	reqFormat, reqRate := playbackRequestParams(r)
	format, bitRate, needs := playbackTranscodePlan(ext, info, reqFormat, reqRate)
	if !needs {
		return false, nil
	}
	var mtime int64
	if st, statErr := os.Stat(raw); statErr == nil {
		mtime = st.ModTime().UnixNano()
	}
	in := transcode.Input{Key: "plugin-" + key, Path: raw, MTime: mtime, Suffix: "." + ext}
	if err := s.transcoder.ServeInputAt(w, r, in, format, bitRate, 0); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) cachedRemoteProbe(key string) (remoteProbeEntry, bool) {
	s.remoteProbeMu.Lock()
	defer s.remoteProbeMu.Unlock()
	entry, ok := s.remoteProbes[key]
	if !ok || time.Since(entry.checkedAt) > playbackCacheTTL {
		return remoteProbeEntry{}, false
	}
	return entry, true
}

func (s *Service) storeRemoteProbe(key string, entry remoteProbeEntry) {
	s.remoteProbeMu.Lock()
	defer s.remoteProbeMu.Unlock()
	if s.remoteProbes == nil {
		s.remoteProbes = map[string]remoteProbeEntry{}
	}
	if len(s.remoteProbes) >= 512 {
		s.remoteProbes = map[string]remoteProbeEntry{}
	}
	entry.checkedAt = time.Now()
	s.remoteProbes[key] = entry
}

func probePluginRange(ctx context.Context, src *Chain, id string) (totalLength int64, contentType string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := src.OpenStream(ctx, id, "bytes=0-0")
	if err != nil {
		return 0, "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return 0, "", false
	}
	contentType = resp.Header.Get("Content-Type")
	if cr := strings.TrimSpace(resp.Header.Get("Content-Range")); cr != "" {
		if _, total, found := strings.Cut(cr, "/"); found {
			if n, parseErr := strconv.ParseInt(strings.TrimSpace(total), 10, 64); parseErr == nil && n > 0 {
				totalLength = n
			}
		}
	}
	return totalLength, contentType, true
}

func (s *Service) servePluginRemote(w http.ResponseWriter, r *http.Request, src *Chain, prefix, id, key, dir string) (bool, error) {
	if r.Method != http.MethodGet {
		return false, nil
	}
	if findCacheAudio(dir) != "" {
		return false, nil
	}
	entry, probed := s.cachedRemoteProbe(key)
	if !probed {
		totalLength, contentType, ok := probePluginRange(r.Context(), src, id)
		if !ok {
			return false, nil
		}
		in, err := src.StreamInput(r.Context(), id)
		if err != nil {
			return false, nil
		}
		probeCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		info, err := probeRemoteMedia(probeCtx, in)
		cancel()
		if err != nil {
			return false, err
		}
		entry = remoteProbeEntry{
			info:        info,
			totalLength: totalLength,
			contentType: contentType,
		}
		s.storeRemoteProbe(key, entry)
	}
	info := entry.info
	in, err := src.StreamInput(r.Context(), id)
	if err != nil {
		return false, nil
	}
	ext := playbackSuffix("", info.format)
	if ext == "" {
		return false, nil
	}
	reqFormat, reqRate := playbackRequestParams(r)
	format, bitRate, needsTranscode := playbackTranscodePlan(ext, info, reqFormat, reqRate)
	if needsTranscode {
		tin := transcode.Input{
			Key:    "plugin-" + key,
			Path:   in.URL,
			Suffix: "." + ext,
			Args:   streamInputArgs(in),
		}
		if err := s.transcoder.ServeInputAt(w, r, tin, format, bitRate, 0); err != nil {
			return false, err
		}
		return true, nil
	}
	mp4Like := ext == "m4a" || ext == "mp4" || ext == "mov" || ext == "m4b" || strings.Contains(info.format, "mp4")
	if mp4Like {
		if !entry.faststartChecked {
			entry.faststart = remoteFaststart(r.Context(), src, id)
			entry.faststartChecked = true
			s.storeRemoteProbe(key, entry)
		}
		if !entry.faststart {
			return false, nil
		}
	}
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	if rangeHeader == "" || rangeHeader == "bytes=0-" {
		if findCacheAudio(dir) != "" {
			return false, nil
		}
		job := s.findOrStartRawCacheJob(src, id, key, dir)
		return s.serveGrowingRaw(w, r, job, src, id, key, dir)
	}
	// Finite Range requests (including AVPlayer's bytes=0-1 probe) also start
	// the single shared raw cache job and stream from the growing cache file,
	// so upstream is contacted once and replay/seek can reuse the local cache.
	if entry.totalLength <= 0 {
		return s.proxyRemoteStream(w, r, src, id, in)
	}
	job := s.findOrStartRawCacheJob(src, id, key, dir)
	return s.serveGrowingRawRange(w, r, job, entry.totalLength, entry.contentType, id, dir)
}

func parseSingleByteRange(raw string, total int64) (start, end int64, ok bool, unsatisfiable bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(raw), "bytes=") || total <= 0 {
		return 0, 0, false, false
	}
	spec := strings.TrimSpace(raw[len("bytes="):])
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, false, false
	}
	left, right, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false, false
	}
	if left == "" {
		n, err := strconv.ParseInt(strings.TrimSpace(right), 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false, false
		}
		if n > total {
			n = total
		}
		return total - n, total - 1, true, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(left), 10, 64)
	if err != nil || start < 0 {
		return 0, 0, false, false
	}
	if start >= total {
		return 0, 0, true, true
	}
	if strings.TrimSpace(right) == "" {
		return start, total - 1, true, false
	}
	end, err = strconv.ParseInt(strings.TrimSpace(right), 10, 64)
	if err != nil || end < start {
		return 0, 0, false, false
	}
	if end >= total {
		end = total - 1
	}
	return start, end, true, false
}

// serveGrowingRawRange answers a finite Range request from the shared growing
// raw cache file with exact 206 headers, streaming bytes as the cache job
// downloads them. It aborts the connection if the job fails mid-response.
func (s *Service) serveGrowingRawRange(w http.ResponseWriter, r *http.Request, job *playbackCacheJob, totalLength int64, fallbackContentType, id, dir string) (bool, error) {
	start, end, ok, unsatisfiable := parseSingleByteRange(r.Header.Get("Range"), totalLength)
	if !ok {
		return false, nil
	}
	if unsatisfiable {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", totalLength))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return true, nil
	}
	ctx := r.Context()
	var f *os.File
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	contentType := fallbackContentType
	for f == nil {
		p, ct := job.rawState()
		if p != "" {
			if opened, err := os.Open(p); err == nil {
				f = opened
				if ct != "" {
					contentType = ct
				}
			}
		}
		if f != nil {
			break
		}
		select {
		case <-job.done:
			if job.err != nil {
				return true, job.err
			}
			p := job.path
			if p == "" {
				p = findCacheAudio(dir)
			}
			if p == "" {
				return true, errors.New("source.stream produced no audio file")
			}
			opened, err := os.Open(p)
			if err != nil {
				return true, err
			}
			f = opened
		case <-job.progress:
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return true, nil
		}
	}
	for {
		if st, err := f.Stat(); err == nil && st.Size() > start {
			break
		} else if err != nil {
			return true, err
		}
		select {
		case <-job.done:
			if job.err != nil {
				return true, job.err
			}
			if st, err := f.Stat(); err != nil || st.Size() <= start {
				return true, errors.New("source.stream ended before requested range")
			}
		case <-job.progress:
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return true, nil
		}
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return true, err
	}
	length := end - start + 1
	buf := make([]byte, 32*1024)
	firstWant := int64(len(buf))
	if length < firstWant {
		firstWant = length
	}
	n, err := f.Read(buf[:firstWant])
	if n == 0 {
		if err == nil || err == io.EOF {
			return true, errors.New("source.stream produced no bytes for requested range")
		}
		return true, err
	}
	ct := contentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, totalLength))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(http.StatusPartialContent)
	flusher, _ := w.(http.Flusher)
	if _, werr := w.Write(buf[:n]); werr != nil {
		return true, nil
	}
	if flusher != nil {
		flusher.Flush()
	}
	written := int64(n)
	for written < length {
		want := int64(len(buf))
		if remaining := length - written; remaining < want {
			want = remaining
		}
		n, rerr := f.Read(buf[:want])
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return true, nil
			}
			written += int64(n)
			if flusher != nil {
				flusher.Flush()
			}
			continue
		}
		if rerr != nil && rerr != io.EOF {
			s.log.Warn("playback range read failed", "id", id, "err", rerr)
			panic(http.ErrAbortHandler)
		}
		select {
		case <-job.progress:
		case <-job.done:
			if job.err != nil {
				s.log.Warn("playback range job failed", "id", id, "err", job.err)
				panic(http.ErrAbortHandler)
			}
			// Drain the final bytes written before done closed.
			n2, rerr2 := f.Read(buf[:want])
			if n2 > 0 {
				if _, werr := w.Write(buf[:n2]); werr != nil {
					return true, nil
				}
				written += int64(n2)
				if flusher != nil {
					flusher.Flush()
				}
				continue
			}
			if rerr2 != nil && rerr2 != io.EOF {
				s.log.Warn("playback range read failed", "id", id, "err", rerr2)
				panic(http.ErrAbortHandler)
			}
			if written < length {
				panic(http.ErrAbortHandler)
			}
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return true, nil
		}
	}
	return true, nil
}

func (s *Service) serveGrowingRaw(w http.ResponseWriter, r *http.Request, job *playbackCacheJob, src *Chain, id, key, dir string) (bool, error) {
	ctx := r.Context()
	var f *os.File
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	var contentType string
	var tmpPath string
	for f == nil {
		tmpPath, contentType = job.rawState()
		if tmpPath != "" {
			if opened, err := os.Open(tmpPath); err == nil {
				f = opened
			}
		}
		if f != nil {
			break
		}
		select {
		case <-job.done:
			if job.err != nil {
				return true, job.err
			}
			if p := job.path; p != "" {
				return true, s.serveCachedFile(w, r, p, "")
			}
			if p := findCacheAudio(dir); p != "" {
				return true, s.serveCachedFile(w, r, p, "")
			}
			return false, errors.New("source.stream produced no audio file")
		case <-job.progress:
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return true, ctx.Err()
		}
	}
	buf := make([]byte, 32*1024)
	var first []byte
	for {
		n, err := f.Read(buf)
		if n > 0 {
			first = append(first, buf[:n]...)
			break
		}
		if err != nil && err != io.EOF {
			return true, err
		}
		select {
		case <-job.done:
			if job.err != nil {
				return true, job.err
			}
			_ = f.Close()
			f = nil
			if p := job.path; p != "" {
				return true, s.serveCachedFile(w, r, p, "")
			}
			return false, errors.New("source.stream produced no audio file")
		case <-job.progress:
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return true, ctx.Err()
		}
	}
	if contentType == "" {
		contentType = media.ContentType(tmpPath)
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if _, err := w.Write(first); err != nil {
		return true, nil
	}
	if flusher != nil {
		flusher.Flush()
	}
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return true, nil
			}
			if flusher != nil {
				flusher.Flush()
			}
			continue
		}
		if err != nil && err != io.EOF {
			s.log.Warn("playback progressive read failed", "id", id, "err", err)
			panic(http.ErrAbortHandler)
		}
		select {
		case <-job.done:
			for {
				n, rerr := f.Read(buf)
				if n > 0 {
					if _, werr := w.Write(buf[:n]); werr != nil {
						return true, nil
					}
					if flusher != nil {
						flusher.Flush()
					}
					continue
				}
				if rerr != nil && rerr != io.EOF {
					s.log.Warn("playback progressive read failed", "id", id, "err", rerr)
					panic(http.ErrAbortHandler)
				}
				if job.err != nil {
					s.log.Warn("playback progressive job failed", "id", id, "err", job.err)
					panic(http.ErrAbortHandler)
				}
				return true, nil
			}
		case <-job.progress:
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return true, nil
		}
	}
}

func (s *Service) proxyRemoteStream(w http.ResponseWriter, r *http.Request, src *Chain, id string, in StreamInput) (bool, error) {
	resp, err := src.OpenStream(r.Context(), id, r.Header.Get("Range"))
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return false, fmt.Errorf("plugin stream status %d", resp.StatusCode)
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", media.ContentType(in.URL))
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return true, nil
	}
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return true, nil
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr == io.EOF {
			return true, nil
		}
		if rerr != nil {
			s.log.Warn("plugin stream proxy failed", "id", id, "err", rerr)
			return true, nil
		}
	}
}

func streamInputArgs(in StreamInput) []string {
	var args []string
	if proxy := strings.TrimSpace(in.Proxy); proxy != "" {
		args = append(args, "-http_proxy", proxy)
	}
	if len(in.Headers) > 0 {
		keys := make([]string, 0, len(in.Headers))
		for k := range in.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		for _, k := range keys {
			b.WriteString(k)
			b.WriteString(": ")
			b.WriteString(in.Headers[k])
			b.WriteString("\r\n")
		}
		args = append(args, "-headers", b.String())
	}
	return args
}

func remoteFaststart(ctx context.Context, src *Chain, id string) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	offset := int64(0)
	for i := 0; i < 64; i++ {
		resp, err := src.OpenStream(ctx, id, fmt.Sprintf("bytes=%d-%d", offset, offset+15))
		if err != nil {
			return false
		}
		if resp.StatusCode != http.StatusPartialContent {
			_ = resp.Body.Close()
			return false
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 16))
		_ = resp.Body.Close()
		if err != nil || len(data) < 8 {
			return false
		}
		size := int64(binary.BigEndian.Uint32(data[0:4]))
		typ := string(data[4:8])
		if size == 1 {
			if len(data) < 16 {
				return false
			}
			size = int64(binary.BigEndian.Uint64(data[8:16]))
		}
		if typ == "moov" {
			return true
		}
		if typ == "mdat" || size < 8 {
			return false
		}
		offset += size
		if offset > 1<<40 {
			return false
		}
	}
	return false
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
