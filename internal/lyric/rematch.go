package lyric

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type rematchRequest struct {
	track    store.Track
	previous *store.Lyric
}

// Lyrics are shared by all listeners. Anyone can fill a gap; only an admin
// can replace an automatic match. Curated lyrics stay under manual control.
func CheckRematch(t store.Track, admin bool) error {
	if t.Missing || t.FilePath == "" {
		return errors.New("请先将歌曲入库")
	}
	switch t.LyricSource {
	case SourceManual, SourceFile, SourceTag, SourceInstrumental, "upload":
		return errors.New("已保留人工或文件歌词")
	}
	if !admin && (t.LyricSource != "" || t.LyricState == store.LyricDone) {
		return errors.New("替换已有歌词需要管理员权限")
	}
	return nil
}

// A client can retry a lyric request while a job is pending. Check the
// durable job before reading a sidecar the worker might be replacing.
func (s *Service) QueueRematch(ctx context.Context, id string, admin bool) error {
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	states, err := s.st.LyricRequests(ctx, []string{id})
	if err != nil {
		return err
	}
	if state, ok := states[id]; ok && state.Busy() {
		return nil
	}
	t, err := s.st.Track(ctx, id)
	if err != nil {
		return err
	}
	previous, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if previous != nil {
		t.LyricSource, t.LyricState = previous.Source, store.LyricDone
	}
	if err := CheckRematch(*t, admin); err != nil {
		return err
	}
	if err := s.st.QueueLyricRequest(ctx, id, previous); err != nil {
		return err
	}
	s.signalRematch()
	return nil
}

func (s *Service) signalRematch() {
	select {
	case s.rematches <- struct{}{}:
	default:
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// A running sweep drains priority requests at safe points. Otherwise this
// worker takes the same scheduler slot, including when recovering on restart.
func (s *Service) runRematches(ctx context.Context) {
	s.signalRematch()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
		s.mu.Lock()
		if s.running {
			s.mu.Unlock()
			continue
		}
		s.running = true
		s.mu.Unlock()
		s.serviceRequests(ctx, "")
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}
}

func (s *Service) serviceRequests(ctx context.Context, current string) bool {
	select {
	case <-s.rematches:
		return s.drainRequests(ctx, current)
	default:
		return false
	}
}

func (s *Service) drainRequests(ctx context.Context, current string) bool {
	handled := false
	for ctx.Err() == nil {
		id, previous, err := s.st.NextLyricRequest(ctx)
		if err != nil {
			s.setError(err)
			return handled
		}
		if id == "" {
			break
		}
		if !s.claimTrack(id) {
			s.signalRematch()
			select {
			case <-ctx.Done():
			case <-time.After(providerGap):
			}
			return handled
		}
		t, err := s.st.Track(ctx, id)
		if err != nil {
			s.releaseTrack(id)
			s.setError(err)
			return handled
		}
		job, cancel := context.WithTimeout(ctx, time.Minute)
		s.setCurrent(*t, "match")
		m, err := s.rematch(job, rematchRequest{*t, previous})
		cancel()
		s.clearCurrent()
		s.releaseTrack(id)
		if ctx.Err() != nil {
			return handled
		}
		if err != nil {
			m.Result, m.Detail = "failed", err.Error()
		}
		s.recordMatch(*t, m)
		if err := s.st.FinishLyricRequest(ctx, id, m.Result); err != nil {
			s.setError(err)
			return handled
		}
		handled = handled || id == current
		select {
		case <-ctx.Done():
			return handled
		case <-time.After(providerGap):
		}
	}
	return handled
}

// Never clear a lyric in anticipation of a successful lookup. A timed lyric
// needs a timed replacement, and edits made during lookup take precedence.
func (s *Service) rematch(ctx context.Context, req rematchRequest) (store.LyricMatch, error) {
	m := store.LyricMatch{Result: "missing", Detail: "manual rematch"}
	match := s.Match
	if req.previous != nil && req.previous.Synced {
		match = s.MatchSynced
	}
	r, err := match(ctx, req.track)
	if err != nil || r == nil {
		return m, err
	}
	m.Provider, m.Local, m.Source, m.RemoteID = r.Provider, r.Local, r.Source, r.RemoteID
	current, err := s.Get(ctx, req.track.ID)
	if err != nil {
		return m, err
	}
	if (current == nil) != (req.previous == nil) || current != nil && *current != *req.previous {
		return m, errors.New("匹配期间歌词已更改，保留现有歌词")
	}
	if current == nil || !sameMainLayer(current.Content, r.Content) {
		// An edit on disk may not have been picked up by the scanner yet.
		t, err := s.st.Track(ctx, req.track.ID)
		if err != nil {
			return m, err
		}
		path := libraryfs.SidecarLyricPath(filepath.Join(s.libraryDir, filepath.FromSlash(t.FilePath)))
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return m, err
		}
		if err == nil && (current == nil || string(data) != current.Content) {
			return m, errors.New("歌词文件已修改，请先重新扫描")
		}
		if err := s.Apply(ctx, req.track, *r); err != nil {
			return m, err
		}
	}
	m.Result = "matched"
	m.DurationDiff = absInt(int(req.track.Duration+0.5) - r.Duration)
	return m, nil
}
