package audioquality

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// Service owns the background audio quality detection queue.
type Service struct {
	st         *store.Store
	libraryDir string
	log        *slog.Logger
	workers    int
	wake       chan struct{}
}

func New(st *store.Store, libraryDir string, log *slog.Logger, workers int) *Service {
	if workers < 1 {
		workers = 4
	}
	if workers > 16 {
		workers = 16
	}
	return &Service{
		st:         st,
		libraryDir: libraryDir,
		log:        log,
		workers:    workers,
		wake:       make(chan struct{}, 1),
	}
}

// Notify wakes idle workers after new work may have been queued.
func (s *Service) Notify() {
	if s == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Start runs the enable/disable supervisor. Detection is off by default and
// begins only after an administrator enables it in the Web admin UI.
func (s *Service) Start(ctx context.Context) {
	if s == nil || s.st == nil {
		return
	}
	go s.supervise(ctx)
}

func (s *Service) supervise(ctx context.Context) {
	var (
		active bool
		cancel context.CancelFunc
		wg     sync.WaitGroup
	)
	stopWorkers := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		wg.Wait()
		active = false
	}
	defer stopWorkers()

	for ctx.Err() == nil {
		enabled, err := s.st.AudioQualityEnabled(ctx)
		if err != nil {
			s.log.Warn("audio quality settings", "err", err)
		} else if enabled && !active {
			if n, err := s.st.EnsureAudioQualityBacklog(ctx); err != nil {
				s.log.Warn("audio quality backlog", "err", err)
			} else if n > 0 {
				s.log.Info("audio quality backlog queued", "count", n)
			}
			if err := s.st.ResetStaleAudioQuality(ctx); err != nil {
				s.log.Warn("audio quality reset stale", "err", err)
			}
			runCtx, runCancel := context.WithCancel(ctx)
			cancel = runCancel
			active = true
			for i := 0; i < s.workers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					s.loop(runCtx)
				}()
			}
			s.log.Info("audio quality detection enabled", "workers", s.workers)
		} else if !enabled && active {
			stopWorkers()
			s.log.Info("audio quality detection disabled")
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.wake:
			timer.Stop()
		}
	}
}

// Notify wakes the supervisor so admin toggles take effect immediately.
func (s *Service) NotifyEnabledChanged() {
	if s == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) loop(ctx context.Context) {
	for ctx.Err() == nil {
		task, track, err := s.st.ClaimNextAudioQuality(ctx, 10*time.Minute)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn("audio quality claim", "err", err)
			}
			s.sleep(ctx, 3*time.Second)
			continue
		}
		if task == nil {
			s.sleep(ctx, 2*time.Second)
			continue
		}
		if track == nil {
			continue
		}
		s.process(ctx, task, track)
	}
}

func (s *Service) sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	case <-s.wake:
	}
}

func fileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Service) process(ctx context.Context, task *store.AudioQuality, track *store.Track) {
	audioPath := filepath.Join(s.libraryDir, filepath.FromSlash(track.FilePath))
	md5sum, err := fileMD5(audioPath)
	if err != nil {
		_ = s.st.FailAudioQuality(ctx, track.ID, task.AudioMD5, err.Error())
		return
	}
	if track.FileMD5 != md5sum {
		if err := s.st.SetTrackFileMD5(ctx, track.ID, md5sum); err != nil {
			s.log.Warn("audio quality save md5", "id", track.ID, "err", err)
		}
		track.FileMD5 = md5sum
	}
	start := time.Now()
	res, err := Analyze(ctx, audioPath, *track)
	if err != nil {
		if ctx.Err() == nil {
			_ = s.st.FailAudioQuality(ctx, track.ID, md5sum, err.Error())
		}
		return
	}
	reasons, _ := json.Marshal(res.Reasons)
	metrics, _ := json.Marshal(res.Metrics)
	ok, err := s.st.FinishAudioQuality(ctx, track.ID, md5sum, store.AudioQuality{
		Verdict:           res.Verdict,
		Confidence:        res.Confidence,
		CutoffHz:          res.CutoffHz,
		NyquistHz:         res.NyquistHz,
		SampleRate:        res.SampleRate,
		BitDepth:          res.BitDepth,
		EffectiveBitDepth: res.EffectiveBitDepth,
		BitRate:           res.BitRate,
		Codec:             res.Codec,
		Reasons:           string(reasons),
		Metrics:           string(metrics),
	})
	if err != nil {
		s.log.Warn("audio quality finish", "id", track.ID, "err", err)
		_ = s.st.FailAudioQuality(ctx, track.ID, md5sum, err.Error())
		return
	}
	if ok {
		s.log.Info("audio quality analyzed", "id", track.ID, "verdict", res.Verdict,
			"cutoffHz", res.CutoffHz, "elapsed", time.Since(start).Round(time.Millisecond))
	}
}
