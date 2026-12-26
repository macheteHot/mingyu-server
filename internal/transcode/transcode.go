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

type transcodeJob struct {
	done    chan struct{}
	dst     string
	tmp     string
	err     error
	started time.Time
}

// Service owns the transcode cache directory and shared in-flight jobs.
// ffmpeg writes to the cache independently of HTTP clients, so a slow or
// disconnected client cannot block other streams and a retry can read the
// same growing output.
type Service struct {
	dir  string
	log  *slog.Logger
	mu   sync.Mutex
	jobs map[string]*transcodeJob
	sem  chan struct{}
}

func New(dir string, log *slog.Logger) *Service {
	return &Service{
		dir:  dir,
		log:  log,
		jobs: map[string]*transcodeJob{},
		sem:  make(chan struct{}, 2),
	}
}

// cacheTarget resolves the target format and its cache path.
func (s *Service) cacheTarget(trackID, srcPath string, srcMTime int64, format string, bitRate int, offsetSeconds float64) (string, spec, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	sp, err := specFor(format, bitRate, srcPath)
	if err != nil {
		return "", spec{}, err
	}

	if srcMTime == 0 {
		if info, statErr := os.Stat(srcPath); statErr == nil {
			srcMTime = info.ModTime().UnixNano()
		}
	}
	safe := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_").Replace(trackID)
	offsetPart := ""
	if offsetSeconds > 0 {
		offsetPart = fmt.Sprintf(".off%s", strconv.FormatFloat(offsetSeconds, 'f', -1, 64))
	}
	name := fmt.Sprintf("%s.%d.%s.%d%s.%s", safe, srcMTime, format, sp.defaultBR, offsetPart, sp.ext)
	return filepath.Join(s.dir, name), sp, nil
}

func transcodeArgs(srcPath string, sp spec, offsetSeconds float64, dst string) []string {
	args := []string{"-v", "error", "-y"}
	if offsetSeconds > 0 {
		args = append(args, "-ss", strconv.FormatFloat(offsetSeconds, 'f', -1, 64))
	}
	args = append(args, "-i", srcPath, "-vn", "-map", "0:a:0")
	args = append(args, sp.args...)
	args = append(args, dst)
	return args
}

// openTranscode returns either a cached target or a shared in-flight job.
func (s *Service) openTranscode(trackID, srcPath string, srcMTime int64, format string, bitRate int, offsetSeconds float64) (dst string, sp spec, job *transcodeJob, cached bool, err error) {
	dst, sp, err = s.cacheTarget(trackID, srcPath, srcMTime, format, bitRate, offsetSeconds)
	if err != nil {
		return "", spec{}, nil, false, err
	}
	s.mu.Lock()
	if _, statErr := os.Stat(dst); statErr == nil {
		s.mu.Unlock()
		return dst, sp, nil, true, nil
	}
	if s.jobs == nil {
		s.jobs = map[string]*transcodeJob{}
	}
	if existing := s.jobs[dst]; existing != nil {
		s.mu.Unlock()
		return dst, sp, existing, false, nil
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		s.mu.Unlock()
		return "", spec{}, nil, false, err
	}
	job = &transcodeJob{
		done:    make(chan struct{}),
		dst:     dst,
		tmp:     dst + ".tmp",
		started: time.Now(),
	}
	s.jobs[dst] = job
	s.mu.Unlock()

	go s.runTranscodeJob(job, trackID, srcPath, sp, format, bitRate, offsetSeconds)
	return dst, sp, job, false, nil
}

func (s *Service) runTranscodeJob(job *transcodeJob, trackID, srcPath string, sp spec, format string, bitRate int, offsetSeconds float64) {
	if s.sem != nil {
		s.sem <- struct{}{}
		defer func() { <-s.sem }()
	}
	err := s.executeTranscode(job, trackID, srcPath, sp, format, offsetSeconds)
	s.mu.Lock()
	if current := s.jobs[job.dst]; current == job {
		delete(s.jobs, job.dst)
	}
	s.mu.Unlock()
	job.err = err
	close(job.done)
}

func (s *Service) executeTranscode(job *transcodeJob, trackID, srcPath string, sp spec, format string, offsetSeconds float64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	_ = os.Remove(job.tmp)
	cmd := exec.CommandContext(ctx, ffmpegBin, transcodeArgs(srcPath, sp, offsetSeconds, "pipe:1")...)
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
	s.log.Info("transcoded", "id", trackID, "format", strings.ToLower(strings.TrimSpace(format)), "bitRate", sp.defaultBR,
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
	if offsetSeconds < 0 {
		offsetSeconds = 0
	}
	dst, sp, job, cached, err := s.openTranscode(trackID, srcPath, srcMTime, format, bitRate, offsetSeconds)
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

// ServeAt serves a transcoded response. It waits for the shared cache job to
// finish and then serves the cached file with http.ServeContent, so GET, HEAD
// and every Range request (including AVPlayer's bytes=0-1 probe) get standard
// 206/416 semantics plus Content-Length, ETag and Last-Modified. A probe warms
// the shared cache instead of starting a second ffmpeg job.
func (s *Service) ServeAt(w http.ResponseWriter, r *http.Request, trackID, srcPath string, srcMTime int64, format string, bitRate int, offsetSeconds float64, opts ...ServeOptions) error {
	requestStarted := time.Now()
	if offsetSeconds < 0 {
		offsetSeconds = 0
	}
	dst, sp, job, cached, err := s.openTranscode(trackID, srcPath, srcMTime, format, bitRate, offsetSeconds)
	if err != nil {
		return err
	}
	if cached {
		s.log.Debug("transcode cache hit", "id", trackID, "format", strings.ToLower(strings.TrimSpace(format)),
			"bitRate", sp.defaultBR, "wait", time.Since(requestStarted).Round(time.Millisecond))
	} else {
		select {
		case <-job.done:
			if job.err != nil {
				return job.err
			}
			s.log.Info("transcode ready", "id", trackID, "format", strings.ToLower(strings.TrimSpace(format)),
				"bitRate", sp.defaultBR, "wait", time.Since(requestStarted).Round(time.Millisecond),
				"jobElapsed", time.Since(job.started).Round(time.Millisecond))
		case <-r.Context().Done():
			// The shared job keeps running so a retry reuses the cache.
			return r.Context().Err()
		}
	}
	return s.serveCached(w, r, dst, sp, trackID, srcPath, srcMTime, format, offsetSeconds, opts...)
}

func (s *Service) serveCached(w http.ResponseWriter, r *http.Request, dst string, sp spec, trackID, srcPath string, srcMTime int64, format string, offsetSeconds float64, opts ...ServeOptions) error {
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
	if strings.EqualFold(strings.TrimSpace(format), "flac") && isDSD(srcPath) {
		sampleRate = 88200
	}
	modtime := time.Time{}
	if srcMTime > 0 {
		modtime = time.Unix(0, srcMTime)
	} else if info, statErr := os.Stat(srcPath); statErr == nil {
		modtime = info.ModTime()
	}
	if modtime.IsZero() {
		modtime = st.ModTime()
	}
	w.Header().Set("Content-Type", sp.contentType)
	media.SetOutputMeta(w.Header(), sp.ext, bitRateKbps, sampleRate, st.Size(), true)
	return media.ServeFileWithModTime(w, r, f, filepath.Base(dst), sp.contentType, modtime)
}
