package online

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	cleanupEstimatePerTrack = 1500 * time.Millisecond
)

// CleanupProcessing describes the metadata cleanup lane for a local track.
type CleanupProcessing struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// LyricsProcessing describes whether lyric lookup is blocked on cleanup or
// otherwise pending.
type LyricsProcessing struct {
	State string `json:"state"`
}

// TrackProcessing is the single polling contract for a local track or plugin
// temporary song id:
// preview -> downloading -> indexing -> metadata_pending -> ready (or failed).
type TrackProcessing struct {
	State           string            `json:"state"`
	MetadataPending bool              `json:"metadataPending,omitempty"`
	ShouldWait      bool              `json:"shouldWait"`
	RetryAfterMs    int64             `json:"retryAfterMs,omitempty"`
	Error           string            `json:"error,omitempty"`
	Cleanup         CleanupProcessing `json:"cleanup"`
	Lyrics          LyricsProcessing  `json:"lyrics"`
}

// LocalTrackProcessing reports the best-effort status when no online service
// is wired (tests/CLI). Production servers use TrackProcessing.
func LocalTrackProcessing(track store.Track) TrackProcessing {
	staged := strings.HasPrefix(track.FilePath, libraryfs.IncomingDir+"/")
	out := TrackProcessing{
		MetadataPending: !track.Locked,
		Cleanup:         CleanupProcessing{State: "done"},
		Lyrics:          LyricsProcessing{State: lyricProcessingState(track)},
	}
	if track.Locked && !staged {
		out.State = "ready"
		return out
	}
	if staged {
		out.State = "indexing"
		out.ShouldWait = true
		out.RetryAfterMs = 1500
		return out
	}
	out.State = "metadata_pending"
	out.Cleanup = CleanupProcessing{State: "paused", Reason: "service_unavailable"}
	return out
}

// TrackProcessing reports cleanup/lyrics queue state for one local track.
func (s *Service) TrackProcessing(ctx context.Context, trackID string) (TrackProcessing, error) {
	if s == nil || s.store == nil {
		return TrackProcessing{}, errors.New("曲库不可用")
	}
	trackID = strings.TrimSpace(trackID)
	track, err := s.store.Track(ctx, trackID)
	if err != nil {
		return TrackProcessing{}, err
	}
	out := TrackProcessing{
		MetadataPending: !track.Locked,
		Lyrics:          LyricsProcessing{State: lyricProcessingState(*track)},
	}
	staged := strings.HasPrefix(track.FilePath, libraryfs.IncomingDir+"/")
	if track.Locked {
		out.Cleanup = CleanupProcessing{State: "done"}
		if staged {
			out.State = "indexing"
			out.ShouldWait = true
			out.RetryAfterMs = 1500
		} else {
			out.State = "ready"
		}
		return out, nil
	}

	settings, _ := s.CleanSettings(ctx)
	aiEnabled := s.ai != nil && s.ai.Enabled(ctx)
	if settings.AutoNew {
		// Ensure a stale/unseen pending track is represented in the queue.
		if _, _, ok, err := s.store.CleanupQueueState(ctx, track.ID); err == nil && !ok {
			_ = s.store.EnqueueCleanupTrack(ctx, track.ID, cleanPriorityBackground)
			s.NotifyCleanNow()
		}
	}

	s.cleanMu.Lock()
	active := s.cleanActive[track.ID]
	s.cleanMu.Unlock()

	item, ahead, queued, err := s.store.CleanupQueueState(ctx, track.ID)
	if err != nil {
		return TrackProcessing{}, err
	}
	eta := cleanupEstimatePerTrack
	if active {
		out.Cleanup.State = "running"
	} else if queued {
		out.Cleanup.State = "queued"
		eta = time.Duration(ahead+1) * cleanupEstimatePerTrack
		if item.NextAt != "" {
			if due, err := time.Parse(time.RFC3339, item.NextAt); err == nil {
				if wait := time.Until(due); wait > 0 {
					eta += wait
				}
			}
		}
		if item.Attempts > 0 {
			out.Cleanup.Reason = "retry"
		}
	} else {
		out.Cleanup.State = "queued"
	}
	if !aiEnabled {
		out.Cleanup.State = "paused"
		out.Cleanup.Reason = "model_disabled"
	} else if !settings.AutoNew {
		out.Cleanup.State = "paused"
		out.Cleanup.Reason = "queue_paused"
	}

	if staged {
		out.State = "indexing"
	} else {
		out.State = "metadata_pending"
	}
	if out.Cleanup.State == "queued" || out.Cleanup.State == "running" {
		retry := int64(eta/time.Millisecond) / 2
		if retry < 1000 {
			retry = 1000
		}
		if retry > 2000 {
			retry = 2000
		}
		out.ShouldWait = true
		out.RetryAfterMs = retry
	}
	return out, nil
}

// PluginDownloadState resolves the public download stage for a plugin
// temporary song. An empty result means an ordinary temporary song that is not
// downloading and has no failure to report. Downloaded tracks are handled by
// TrackProcessing before this is called.
func (s *Service) PluginDownloadState(preview store.PluginTrack) string {
	if s != nil && s.PluginDownloading(preview) {
		return "downloading"
	}
	switch strings.TrimSpace(preview.DownloadState) {
	case "failed":
		return "failed"
	case "downloading":
		// The in-memory job is gone after a restart; treat as failed instead of
		// making the client poll forever.
		return "failed"
	default:
		return ""
	}
}

// PluginProcessing reports the lifecycle state of a plugin temporary song
// before its library track exists.
func (s *Service) PluginProcessing(preview store.PluginTrack) TrackProcessing {
	out := TrackProcessing{
		State:   "preview",
		Cleanup: CleanupProcessing{State: "preview"},
		Lyrics:  LyricsProcessing{State: "waiting_download"},
	}
	switch s.PluginDownloadState(preview) {
	case "downloading":
		out.State = "downloading"
		out.ShouldWait = true
		out.RetryAfterMs = 1500
		out.Cleanup = CleanupProcessing{State: "waiting_download"}
	case "failed":
		out.State = "failed"
		out.Error = preview.DownloadError
		if out.Error == "" {
			out.Error = "下载失败"
		}
		out.Cleanup = CleanupProcessing{State: "failed"}
	}
	return out
}

func lyricProcessingState(t store.Track) string {
	if t.LyricState == store.LyricDone {
		return "done"
	}
	if !t.Locked && t.OriginType != "" {
		return "waiting_cleanup"
	}
	switch t.LyricState {
	case store.LyricMissing:
		return "missing"
	case store.LyricPending:
		return "queued"
	default:
		return "pending"
	}
}
