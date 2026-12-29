// Package transcode converts library audio into client-friendly formats with
// ffmpeg and caches the result by track id, source mtime and target format.
package transcode

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// ffmpegBin is a seam for tests; production uses ffmpeg from PATH.
var ffmpegBin = "ffmpeg"

type spec struct {
	ext         string
	contentType string
	args        []string
	defaultBR   int
}

func specFor(format string, bitRate int, srcPath string) (spec, error) {
	if bitRate <= 0 {
		switch format {
		case "mp3":
			bitRate = 192
		case "aac":
			bitRate = 128
		case "opus":
			bitRate = 96
		default:
			bitRate = 0
		}
	}
	if bitRate > 512 {
		bitRate = 512
	}
	rate := fmt.Sprintf("%dk", bitRate)

	switch format {
	case "mp3":
		return spec{ext: "mp3", contentType: "audio/mpeg", defaultBR: bitRate,
			args: []string{"-c:a", "libmp3lame", "-b:a", rate, "-f", "mp3"}}, nil
	case "aac":
		return spec{ext: "aac", contentType: "audio/aac", defaultBR: bitRate,
			args: []string{"-c:a", "aac", "-b:a", rate, "-f", "adts"}}, nil
	case "opus":
		return spec{ext: "ogg", contentType: "audio/ogg", defaultBR: bitRate,
			args: []string{"-c:a", "libopus", "-b:a", rate, "-f", "ogg"}}, nil
	case "flac":
		args := []string{"-c:a", "flac"}
		if isDSD(srcPath) {
			// ffmpeg decodes DSD to 352.8 kHz PCM, and the ultrasonic noise
			// barely compresses: one track is ~500 MB. 88.2 kHz/24-bit is the
			// usual DSD -> PCM target and stays streamable.
			args = append(args, "-ar", "88200", "-sample_fmt", "s32")
		}
		args = append(args, "-f", "flac")
		return spec{ext: "flac", contentType: "audio/flac", args: args}, nil
	case "wav":
		return spec{ext: "wav", contentType: "audio/wav",
			args: []string{"-c:a", "pcm_s16le", "-f", "wav"}}, nil
	}
	return spec{}, fmt.Errorf("unsupported format %q", format)
}

// isDSD reports whether srcPath is a DSD container (DSF or DSDIFF).
func isDSD(srcPath string) bool {
	switch strings.ToLower(filepath.Ext(srcPath)) {
	case ".dsf", ".dff":
		return true
	}
	return false
}

// Input describes the audio source for one transcode cache entry. Path is
// normally a local file; plugin playback may pass an HTTP stream URL together
// with extra ffmpeg input options in Args (for example -headers/-http_proxy).
type Input struct {
	Key    string
	Path   string
	MTime  int64
	Suffix string
	Args   []string
}

func inputSuffix(in Input) string {
	suffix := strings.TrimSpace(in.Suffix)
	if suffix == "" {
		return filepath.Ext(in.Path)
	}
	if !strings.HasPrefix(suffix, ".") {
		suffix = "." + suffix
	}
	return suffix
}

type transcodeJob struct {
	done          chan struct{}
	progress      chan struct{}
	dst           string
	tmp           string
	err           error
	started       time.Time
	in            Input
	sp            spec
	format        string
	bitRate       int
	offsetSeconds float64
	prewarm       bool
	prewarmUser   string
	dispatched    bool
	canceled      bool
}

func (j *transcodeJob) signalProgress() {
	if j.progress == nil {
		return
	}
	select {
	case j.progress <- struct{}{}:
	default:
	}
}

// Service owns the transcode cache directory and shared in-flight jobs.
// ffmpeg writes to the cache independently of HTTP clients, so a slow or
// disconnected client cannot block other streams and a retry can read the
// same growing output.
type Service struct {
	dir            string
	log            *slog.Logger
	mu             sync.Mutex
	jobs           map[string]*transcodeJob
	sem            chan struct{}
	disableCache   bool
	queueHigh      []*transcodeJob
	queueLow       []*transcodeJob
	running        int
	pendingPrewarm map[string]*transcodeJob
}

var tmpSeq atomic.Uint64

// SetDisableCache makes every new request bypass existing cache files. Used
// for latency testing; concurrent requests for the same target still share one
// in-flight ffmpeg job, and all jobs run through the normal concurrency limit.
func (s *Service) SetDisableCache(disabled bool) {
	s.mu.Lock()
	s.disableCache = disabled
	s.mu.Unlock()
}

// CacheDisabled reports whether DisableCache testing mode is active.
func (s *Service) CacheDisabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disableCache
}

const (
	defaultMaxConcurrent = 5
	maxMaxConcurrent     = 32
)

func New(dir string, log *slog.Logger, maxConcurrent ...int) *Service {
	n := defaultMaxConcurrent
	if len(maxConcurrent) > 0 && maxConcurrent[0] > 0 {
		n = maxConcurrent[0]
	}
	if n > maxMaxConcurrent {
		n = maxMaxConcurrent
	}
	return &Service{
		dir:            dir,
		log:            log,
		jobs:           map[string]*transcodeJob{},
		sem:            make(chan struct{}, n),
		pendingPrewarm: map[string]*transcodeJob{},
	}
}

// cacheTarget resolves the target format and its cache path.
func (s *Service) cacheTarget(in Input, format string, bitRate int, offsetSeconds float64) (string, spec, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	sp, err := specFor(format, bitRate, inputSuffix(in))
	if err != nil {
		return "", spec{}, err
	}

	if in.MTime == 0 && !strings.Contains(in.Path, "://") {
		if info, statErr := os.Stat(in.Path); statErr == nil {
			in.MTime = info.ModTime().UnixNano()
		}
	}
	key := in.Key
	if key == "" {
		key = in.Path
	}
	safe := cacheSafeKey(key)
	offsetPart := ""
	if offsetSeconds > 0 {
		offsetPart = fmt.Sprintf(".off%s", strconv.FormatFloat(offsetSeconds, 'f', -1, 64))
	}
	name := fmt.Sprintf("%s.%d.%s.%d%s.%s", safe, in.MTime, format, sp.defaultBR, offsetPart, sp.ext)
	return filepath.Join(s.dir, name), sp, nil
}

func transcodeArgs(in Input, sp spec, offsetSeconds float64, dst string) []string {
	args := []string{"-v", "error", "-y"}
	args = append(args, in.Args...)
	if offsetSeconds > 0 {
		args = append(args, "-ss", strconv.FormatFloat(offsetSeconds, 'f', -1, 64))
	}
	args = append(args, "-i", in.Path, "-vn", "-map", "0:a:0")
	args = append(args, sp.args...)
	args = append(args, dst)
	return args
}

// cacheSafeKey maps a track key to the filename-safe prefix used in the cache.
func cacheSafeKey(key string) string {
	return strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_").Replace(key)
}

// RemoveTrackCache deletes every cached transcode derived from one track and
// cancels queued prewarm jobs for it. Running jobs may still finish writing
// their old (mtime-keyed) output, which a replaced source can never hit again.
func (s *Service) RemoveTrackCache(trackID string) (int, error) {
	if s == nil {
		return 0, nil
	}
	trackID = strings.TrimSpace(trackID)
	if trackID == "" {
		return 0, nil
	}
	prefix := cacheSafeKey(trackID) + "."
	s.mu.Lock()
	for _, job := range s.jobs {
		if job.in.Key == trackID && !job.dispatched {
			s.cancelQueuedJobLocked(job)
		}
	}
	s.mu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.dir, entry.Name())); err != nil && !os.IsNotExist(err) {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// openTranscode returns either a cached target or a shared in-flight job.
func (s *Service) openTranscode(in Input, format string, bitRate int, offsetSeconds float64) (dst string, sp spec, job *transcodeJob, cached bool, err error) {
	dst, sp, job, cached, _, err = s.openTranscodeJob(in, format, bitRate, offsetSeconds, false, "")
	return dst, sp, job, cached, err
}

func (s *Service) openTranscodeJob(in Input, format string, bitRate int, offsetSeconds float64, prewarm bool, prewarmUser string) (dst string, sp spec, job *transcodeJob, cached bool, state string, err error) {
	dst, sp, err = s.cacheTarget(in, format, bitRate, offsetSeconds)
	if err != nil {
		return "", spec{}, nil, false, "", err
	}
	s.mu.Lock()
	disableCache := s.disableCache
	if !disableCache {
		if _, statErr := os.Stat(dst); statErr == nil {
			s.mu.Unlock()
			return dst, sp, nil, true, "cached", nil
		}
	}
	if s.jobs == nil {
		s.jobs = map[string]*transcodeJob{}
	}
	if prewarm && prewarmUser != "" {
		if s.pendingPrewarm == nil {
			s.pendingPrewarm = map[string]*transcodeJob{}
		}
		if old := s.pendingPrewarm[prewarmUser]; old != nil && old.dst != dst {
			s.cancelQueuedJobLocked(old)
		}
	}
	if existing := s.jobs[dst]; existing != nil {
		if !prewarm {
			s.promoteJobLocked(existing)
		}
		if existing.dispatched {
			state = "running"
		} else {
			state = "queued"
		}
		s.mu.Unlock()
		return dst, sp, existing, false, state, nil
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		s.mu.Unlock()
		return "", spec{}, nil, false, "", err
	}
	tmp := dst + ".tmp"
	if disableCache {
		tmp = fmt.Sprintf("%s.%d.%d.tmp", dst, os.Getpid(), tmpSeq.Add(1))
	}
	job = &transcodeJob{
		done:          make(chan struct{}),
		progress:      make(chan struct{}, 1),
		dst:           dst,
		tmp:           tmp,
		started:       time.Now(),
		in:            in,
		sp:            sp,
		format:        format,
		bitRate:       bitRate,
		offsetSeconds: offsetSeconds,
		prewarm:       prewarm,
		prewarmUser:   prewarmUser,
	}
	s.jobs[dst] = job
	if prewarm {
		if prewarmUser != "" {
			s.pendingPrewarm[prewarmUser] = job
		}
		s.queueLow = append(s.queueLow, job)
	} else {
		s.queueHigh = append(s.queueHigh, job)
	}
	s.dispatchLocked()
	if job.dispatched {
		state = "started"
	} else {
		state = "queued"
	}
	s.mu.Unlock()
	return dst, sp, job, false, state, nil
}

func (s *Service) cancelQueuedJobLocked(job *transcodeJob) {
	if job == nil || job.canceled || job.dispatched {
		return
	}
	job.canceled = true
	job.err = context.Canceled
	if current := s.jobs[job.dst]; current == job {
		delete(s.jobs, job.dst)
	}
	if job.prewarmUser != "" && s.pendingPrewarm[job.prewarmUser] == job {
		delete(s.pendingPrewarm, job.prewarmUser)
	}
	s.removeQueuedJobLocked(job)
	close(job.done)
}

func (s *Service) removeQueuedJobLocked(job *transcodeJob) {
	for i, j := range s.queueHigh {
		if j == job {
			s.queueHigh = append(s.queueHigh[:i], s.queueHigh[i+1:]...)
			break
		}
	}
	for i, j := range s.queueLow {
		if j == job {
			s.queueLow = append(s.queueLow[:i], s.queueLow[i+1:]...)
			break
		}
	}
}

func (s *Service) promoteJobLocked(job *transcodeJob) {
	if job == nil || job.dispatched || job.canceled || !job.prewarm {
		return
	}
	job.prewarm = false
	if job.prewarmUser != "" {
		if s.pendingPrewarm[job.prewarmUser] == job {
			delete(s.pendingPrewarm, job.prewarmUser)
		}
		job.prewarmUser = ""
	}
	s.removeQueuedJobLocked(job)
	s.queueHigh = append([]*transcodeJob{job}, s.queueHigh...)
	s.dispatchLocked()
}

func (s *Service) dispatchLocked() {
	max := cap(s.sem)
	if max <= 0 {
		max = defaultMaxConcurrent
	}
	for s.running < max {
		var job *transcodeJob
		if len(s.queueHigh) > 0 {
			job = s.queueHigh[0]
			s.queueHigh = s.queueHigh[1:]
		} else if len(s.queueLow) > 0 {
			job = s.queueLow[0]
			s.queueLow = s.queueLow[1:]
		} else {
			return
		}
		if job.canceled {
			continue
		}
		if job.prewarmUser != "" && s.pendingPrewarm[job.prewarmUser] == job {
			delete(s.pendingPrewarm, job.prewarmUser)
		}
		job.dispatched = true
		s.running++
		go s.runTranscodeJob(job)
	}
}

func (s *Service) runTranscodeJob(job *transcodeJob) {
	err := s.executeTranscode(job, job.in, job.sp, job.format, job.offsetSeconds)
	s.mu.Lock()
	if current := s.jobs[job.dst]; current == job {
		delete(s.jobs, job.dst)
	}
	if job.prewarmUser != "" && s.pendingPrewarm[job.prewarmUser] == job {
		delete(s.pendingPrewarm, job.prewarmUser)
	}
	job.err = err
	if s.running > 0 {
		s.running--
	}
	close(job.done)
	s.dispatchLocked()
	s.mu.Unlock()
}

// Prewarm starts or reuses a transcode job without waiting for it. The returned
// state is one of cached, running, started or queued. Prewarm jobs are queued
// behind foreground playback requests; userID bounds each user to one pending
// prewarm task.
func (s *Service) Prewarm(in Input, format string, bitRate int, offsetSeconds float64, userID string) (string, error) {
	if offsetSeconds < 0 {
		offsetSeconds = 0
	}
	_, _, _, cached, state, err := s.openTranscodeJob(in, format, bitRate, offsetSeconds, true, strings.TrimSpace(userID))
	if err != nil {
		return "", err
	}
	if cached {
		return "cached", nil
	}
	return state, nil
}

func (s *Service) executeTranscode(job *transcodeJob, in Input, sp spec, format string, offsetSeconds float64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	_ = os.Remove(job.tmp)
	cmd := exec.CommandContext(ctx, ffmpegBin, transcodeArgs(in, sp, offsetSeconds, "pipe:1")...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		msg := textutil.FirstLine(stderr.String(), err.Error())
		if msg == "" {
			msg = "transcode failed"
		}
		return fmt.Errorf("%s", msg)
	}
	tmpFile, err := os.Create(job.tmp)
	if err != nil {
		cancel()
		_ = cmd.Wait()
		_ = os.Remove(job.tmp)
		return err
	}
	job.signalProgress()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(job.tmp)
	}

	buf := make([]byte, 128*1024)
	var streamErr error
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			if _, werr := tmpFile.Write(buf[:n]); werr != nil {
				streamErr = werr
				break
			}
			job.signalProgress()
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			streamErr = readErr
			break
		}
	}
	if streamErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if streamErr != nil || waitErr != nil {
		cleanup()
		msgSource := stderr.String()
		if waitErr != nil {
			msgSource = textutil.FirstLine(stderr.String(), waitErr.Error())
		}
		if msgSource == "" {
			if streamErr != nil {
				msgSource = streamErr.Error()
			} else {
				msgSource = "transcode failed"
			}
		}
		return fmt.Errorf("%s", msgSource)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(job.tmp)
		return err
	}
	if err := os.Rename(job.tmp, job.dst); err != nil {
		_ = os.Remove(job.tmp)
		return err
	}
	s.log.Info("transcoded", "id", in.Key, "format", strings.ToLower(strings.TrimSpace(format)), "bitRate", sp.defaultBR,
		"file", filepath.Base(job.dst), "elapsed", time.Since(job.started).Round(time.Millisecond), "streamed", true)
	return nil
}

// Transcode returns a cached transcoded file, generating it on first use.
func (s *Service) Transcode(ctx context.Context, trackID, srcPath string, srcMTime int64, format string, bitRate int) (string, string, error) {
	return s.TranscodeAt(ctx, trackID, srcPath, srcMTime, format, bitRate, 0)
}

// TranscodeAt is Transcode starting at offsetSeconds into the source. A
// non-zero offset gets its own cache entry because the audio bytes differ.
func (s *Service) TranscodeAt(ctx context.Context, trackID, srcPath string, srcMTime int64, format string, bitRate int, offsetSeconds float64) (string, string, error) {
	return s.transcodeInputAt(ctx, Input{Key: trackID, Path: srcPath, MTime: srcMTime}, format, bitRate, offsetSeconds)
}

func (s *Service) transcodeInputAt(ctx context.Context, in Input, format string, bitRate int, offsetSeconds float64) (string, string, error) {
	if offsetSeconds < 0 {
		offsetSeconds = 0
	}
	dst, sp, job, cached, err := s.openTranscode(in, format, bitRate, offsetSeconds)
	if err != nil {
		return "", "", err
	}
	if cached {
		return dst, sp.contentType, nil
	}
	select {
	case <-job.done:
		if job.err != nil {
			return "", "", job.err
		}
		return dst, sp.contentType, nil
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
}

// ServeOptions carries optional metadata used for X-Mingyu-* response headers
// when serving a transcode.
type ServeOptions struct {
	SampleRate      int
	DurationSeconds float64
}

// ServeAt serves a transcoded response. Only verified progressive output
// formats (currently mp3) stream an in-progress transcode immediately for a
// plain non-AVPlayer GET/bytes=0- or explicit progressive=1 request. AVPlayer
// probes (Range: bytes=0-1, Icy-Metadata, X-Playback-Session-Id or
// AppleCoreMedia) wait for the shared cache job so they receive exact
// Content-Length/Content-Range headers instead of an unbounded 200 stream.
// Other formats and finite Range/HEAD/conditional requests wait as well; once
// cached, every request uses exact 206/416 semantics.
func (s *Service) ServeAt(w http.ResponseWriter, r *http.Request, trackID, srcPath string, srcMTime int64, format string, bitRate int, offsetSeconds float64, opts ...ServeOptions) error {
	return s.ServeInputAt(w, r, Input{Key: trackID, Path: srcPath, MTime: srcMTime}, format, bitRate, offsetSeconds, opts...)
}

// ServeInputAt is ServeAt for a local path or a remote ffmpeg input (see
// Input). It shares the same cache, job deduplication and concurrency limit.
func (s *Service) ServeInputAt(w http.ResponseWriter, r *http.Request, in Input, format string, bitRate int, offsetSeconds float64, opts ...ServeOptions) error {
	requestStarted := time.Now()
	if offsetSeconds < 0 {
		offsetSeconds = 0
	}
	dst, sp, job, cached, err := s.openTranscode(in, format, bitRate, offsetSeconds)
	if err != nil {
		return err
	}
	if cached {
		s.log.Debug("transcode cache hit", "id", in.Key, "format", strings.ToLower(strings.TrimSpace(format)),
			"bitRate", sp.defaultBR, "wait", time.Since(requestStarted).Round(time.Millisecond))
		return s.serveCached(w, r, dst, sp, in, format, offsetSeconds, opts...)
	}
	if progressiveRequest(r) && progressiveFormatAllowed(format) && w.Header().Get("Content-Disposition") == "" {
		return s.serveProgressive(w, r, job, sp, in, format, offsetSeconds, opts...)
	}
	select {
	case <-job.done:
		if job.err != nil {
			return job.err
		}
		s.log.Info("transcode ready", "id", in.Key, "format", strings.ToLower(strings.TrimSpace(format)),
			"bitRate", sp.defaultBR, "wait", time.Since(requestStarted).Round(time.Millisecond),
			"jobElapsed", time.Since(job.started).Round(time.Millisecond),
			"range", r.Header.Get("Range"), "progressive", false)
	case <-r.Context().Done():
		// The shared job keeps running so a retry reuses the cache.
		return r.Context().Err()
	}
	return s.serveCached(w, r, dst, sp, in, format, offsetSeconds, opts...)
}

// progressiveRequest reports whether the request can be answered before the
// transcode finishes. Conditional requests and non-initial byte ranges need
// the final size/ETag, so they wait for the completed cache. AVPlayer requests
// also wait: its bytes=0-1 probe and early no-Range retry with Icy-Metadata
// abort immediately if handed an unbounded 200 stream, so they must receive
// exact 206/200 headers from the completed cache. Plain browser GETs and
// open-ended bytes=0- ranges may still start progressively, and progressive=1
// remains an explicit opt-in.
func progressiveRequest(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	for _, h := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	if v := strings.TrimSpace(r.URL.Query().Get("progressive")); v == "1" || strings.EqualFold(v, "true") {
		return true
	}
	if avPlayerRequest(r) {
		return false
	}
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	return rangeHeader == "" || rangeHeader == "bytes=0-"
}

// avPlayerRequest detects AVPlayer/CoreMedia stream requests. AVPlayer first
// sends Range: bytes=0-1, then may retry with Icy-Metadata: 1 or a playback
// session header; it does not accept an unsatisfied Range answered by an
// unbounded progressive 200.
func avPlayerRequest(r *http.Request) bool {
	if v := strings.TrimSpace(r.Header.Get("Icy-Metadata")); v != "" && v != "0" {
		return true
	}
	if strings.TrimSpace(r.Header.Get("X-Playback-Session-Id")) != "" {
		return true
	}
	ua := strings.ToLower(r.Header.Get("User-Agent"))
	return strings.Contains(ua, "applecoremedia") || strings.Contains(ua, "avfoundation")
}

// progressiveFormatAllowed limits the progressive 200 strategy to output
// formats verified to play in AVPlayer; other formats keep exact 206 headers
// from the completed cache.
func progressiveFormatAllowed(format string) bool {
	return strings.EqualFold(strings.TrimSpace(format), "mp3")
}

// serveProgressive starts a response from the growing temporary output while
// the shared transcode job continues in the background. If the job finishes
// before the first byte is available, it falls back to the cached response so
// small/fast outputs still get full Content-Length/ETag/Range headers.
func (s *Service) serveProgressive(w http.ResponseWriter, r *http.Request, job *transcodeJob, sp spec, in Input, format string, offsetSeconds float64, opts ...ServeOptions) error {
	ctx := r.Context()
	var f *os.File
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()

	buf := make([]byte, 32*1024)
	var first []byte
	for {
		if f == nil {
			opened, err := os.Open(job.tmp)
			if err == nil {
				f = opened
			} else {
				select {
				case <-job.done:
					if job.err != nil {
						return job.err
					}
					return s.serveCached(w, r, job.dst, sp, in, format, offsetSeconds, opts...)
				case <-job.progress:
					continue
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		n, err := f.Read(buf)
		if n > 0 {
			first = append(first, buf[:n]...)
			break
		}
		if err != nil && err != io.EOF {
			return err
		}
		select {
		case <-job.done:
			if job.err != nil {
				return job.err
			}
			_ = f.Close()
			f = nil
			return s.serveCached(w, r, job.dst, sp, in, format, offsetSeconds, opts...)
		case <-job.progress:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	var opt ServeOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	bitRateKbps := sp.defaultBR
	sampleRate := opt.SampleRate
	if strings.EqualFold(strings.TrimSpace(format), "flac") && isDSD(inputSuffix(in)) {
		sampleRate = 88200
	}
	w.Header().Set("Content-Type", sp.contentType)
	media.SetOutputMeta(w.Header(), sp.ext, bitRateKbps, sampleRate, 0, true)
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if _, err := w.Write(first); err != nil {
		return nil
	}
	if flusher != nil {
		flusher.Flush()
	}
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return nil
			}
			if flusher != nil {
				flusher.Flush()
			}
			continue
		}
		if err != nil && err != io.EOF {
			s.log.Warn("transcode progressive read failed", "id", in.Key, "err", err)
			panic(http.ErrAbortHandler)
		}
		select {
		case <-job.done:
			for {
				n, rerr := f.Read(buf)
				if n > 0 {
					if _, werr := w.Write(buf[:n]); werr != nil {
						return nil
					}
					if flusher != nil {
						flusher.Flush()
					}
					continue
				}
				if rerr != nil && rerr != io.EOF {
					s.log.Warn("transcode progressive read failed", "id", in.Key, "err", rerr)
					panic(http.ErrAbortHandler)
				}
				if job.err != nil {
					// Headers are already sent; abort the connection instead
					// of ending on a clean EOF so the player does not treat a
					// truncated stream as a normally ended track.
					s.log.Warn("transcode progressive job failed", "id", in.Key, "err", job.err)
					panic(http.ErrAbortHandler)
				}
				return nil
			}
		case <-job.progress:
		case <-ctx.Done():
			// The shared job keeps running so a retry reuses the cache.
			return nil
		}
	}
}

func (s *Service) serveCached(w http.ResponseWriter, r *http.Request, dst string, sp spec, in Input, format string, offsetSeconds float64, opts ...ServeOptions) error {
	f, err := os.Open(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	var opt ServeOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	bitRateKbps := sp.defaultBR
	if bitRateKbps == 0 && opt.DurationSeconds > 0 && st.Size() > 0 {
		bitRateKbps = int(float64(st.Size()) * 8 / 1000 / opt.DurationSeconds)
	}
	sampleRate := opt.SampleRate
	if strings.EqualFold(strings.TrimSpace(format), "flac") && isDSD(inputSuffix(in)) {
		sampleRate = 88200
	}
	modtime := time.Time{}
	if in.MTime > 0 {
		modtime = time.Unix(0, in.MTime)
	} else if !strings.Contains(in.Path, "://") {
		if info, statErr := os.Stat(in.Path); statErr == nil {
			modtime = info.ModTime()
		}
	}
	if modtime.IsZero() {
		modtime = st.ModTime()
	}
	w.Header().Set("Content-Type", sp.contentType)
	media.SetOutputMeta(w.Header(), sp.ext, bitRateKbps, sampleRate, st.Size(), true)
	return media.ServeFileWithModTime(w, r, f, filepath.Base(dst), sp.contentType, modtime)
}
