package online

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OnlineCoverPrefix marks cover ids owned by the temporary online cover cache.
// They are made from a hash of (source, remote id), so the same track always
// gets the same id while arbitrary URL ids stay within the cover-id length cap.
const OnlineCoverPrefix = "oc-"

type onlineCoverRef struct {
	Source string `json:"source"`
	ID     string `json:"id"`
}

type onlineCoverJob struct {
	done chan struct{}
	err  error
}

// OnlineCoverID returns the stable cover cache id for one source track.
func OnlineCoverID(sourceName, id string) string {
	sum := sha256.Sum256([]byte(sourceName + "\x00" + id))
	return OnlineCoverPrefix + hex.EncodeToString(sum[:24])
}

func (s *Service) coverRefsPath() string {
	return filepath.Join(s.cacheDir, "online_covers.json")
}

func (s *Service) loadCoverRefsLocked() {
	if s.coverRefsLoaded {
		return
	}
	s.coverRefsLoaded = true
	if s.coverRefs == nil {
		s.coverRefs = map[string]onlineCoverRef{}
	}
	data, err := os.ReadFile(s.coverRefsPath())
	if err != nil || len(data) == 0 {
		return
	}
	var saved map[string]onlineCoverRef
	if json.Unmarshal(data, &saved) == nil {
		for k, v := range saved {
			if strings.HasPrefix(k, OnlineCoverPrefix) && v.Source != "" && v.ID != "" {
				s.coverRefs[k] = v
			}
		}
	}
}

func (s *Service) saveCoverRefsLocked() {
	data, err := json.Marshal(s.coverRefs)
	if err != nil {
		return
	}
	if err := os.MkdirAll(s.cacheDir, 0o700); err != nil {
		return
	}
	path := s.coverRefsPath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// CoverRef returns the core-owned cover id for a virtual source track and
// remembers how to resolve it back to the plugin when the client requests the
// image. The mapping is persisted so cached covers keep working after restart.
func (s *Service) CoverRef(prefix, id string) string {
	if s == nil || !s.Enabled() || strings.TrimSpace(id) == "" {
		return ""
	}
	src := s.sourceByPrefix(prefix)
	if src == nil {
		src = s.sourceByName(prefix)
	}
	if src == nil {
		return ""
	}
	return s.coverRefBySource(src.Def().Name, id)
}

func (s *Service) coverRefBySource(sourceName, id string) string {
	if sourceName == "" || strings.TrimSpace(id) == "" {
		return ""
	}
	coverID := OnlineCoverID(sourceName, id)
	s.coverMu.Lock()
	defer s.coverMu.Unlock()
	s.loadCoverRefsLocked()
	if _, ok := s.coverRefs[coverID]; !ok {
		if s.coverRefs == nil {
			s.coverRefs = map[string]onlineCoverRef{}
		}
		s.coverRefs[coverID] = onlineCoverRef{Source: sourceName, ID: id}
		s.saveCoverRefsLocked()
	}
	return coverID
}

func (s *Service) lookupCoverRef(coverID string) (onlineCoverRef, bool) {
	s.coverMu.Lock()
	defer s.coverMu.Unlock()
	s.loadCoverRefsLocked()
	ref, ok := s.coverRefs[coverID]
	return ref, ok
}

// EnsureOnlineCover fetches a plugin thumbnail into the core cover cache as a
// JPEG. Concurrent requests for the same cover share one fetch/convert job.
func (s *Service) EnsureOnlineCover(ctx context.Context, coverID, destJPEG string) error {
	if !strings.HasPrefix(coverID, OnlineCoverPrefix) {
		return errors.New("not an online cover id")
	}
	ref, ok := s.lookupCoverRef(coverID)
	if !ok {
		return errors.New("unknown online cover")
	}
	if st, err := os.Stat(destJPEG); err == nil && st.Size() > 0 {
		return nil
	}
	s.coverMu.Lock()
	if s.coverJobs == nil {
		s.coverJobs = map[string]*onlineCoverJob{}
	}
	if job, exists := s.coverJobs[coverID]; exists {
		s.coverMu.Unlock()
		select {
		case <-job.done:
			return job.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	job := &onlineCoverJob{done: make(chan struct{})}
	s.coverJobs[coverID] = job
	s.coverMu.Unlock()

	go func() {
		jobCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		job.err = s.fetchOnlineCoverJPEG(jobCtx, ref, destJPEG)
		s.coverMu.Lock()
		if s.coverJobs[coverID] == job {
			delete(s.coverJobs, coverID)
		}
		s.coverMu.Unlock()
		close(job.done)
	}()

	select {
	case <-job.done:
		return job.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// EnsureCoverJPEG fetches a source thumbnail and stores it as a JPEG at
// destJPEG. Plugins may return JPEG, PNG or WebP; the core converts the latter
// two so every cover endpoint can serve image/jpeg consistently.
func (s *Service) EnsureCoverJPEG(ctx context.Context, sourceName, id, destJPEG string) error {
	if st, err := os.Stat(destJPEG); err == nil && st.Size() > 0 {
		return nil
	}
	base := strings.TrimSuffix(destJPEG, filepath.Ext(destJPEG)) + ".src"
	cleanup := func() {
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			_ = os.Remove(base + ext)
		}
	}
	cleanup()
	defer cleanup()
	if err := os.MkdirAll(filepath.Dir(destJPEG), 0o755); err != nil {
		return err
	}
	if err := s.EnsureCover(ctx, sourceName, id, base); err != nil {
		return err
	}
	srcPath := ""
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		if st, err := os.Stat(base + ext); err == nil && st.Size() > 0 {
			srcPath = base + ext
			break
		}
	}
	if srcPath == "" {
		return errors.New("cover source produced no image")
	}
	if strings.EqualFold(filepath.Ext(srcPath), ".jpg") || strings.EqualFold(filepath.Ext(srcPath), ".jpeg") {
		return os.Rename(srcPath, destJPEG)
	}
	tmp := destJPEG + ".tmp.jpg"
	_ = os.Remove(tmp)
	if err := convertImage(ctx, srcPath, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, destJPEG); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Service) fetchOnlineCoverJPEG(ctx context.Context, ref onlineCoverRef, destJPEG string) error {
	return s.EnsureCoverJPEG(ctx, ref.Source, ref.ID, destJPEG)
}
