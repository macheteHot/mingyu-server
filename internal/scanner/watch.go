package scanner

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/macheteHot/mingyu-server/internal/media"
)

// Watch watches root recursively and starts a debounced incremental scan when
// audio files or lyric/cover sidecars change. It blocks until ctx is canceled,
// so callers normally run it in its own goroutine. Downloads under hidden
// directories (.incoming) are excluded because the downloader indexes them
// explicitly.
func (s *Scanner) Watch(ctx context.Context, root string, debounce time.Duration) error {
	retry := 2 * time.Second
	if debounce <= 0 {
		debounce = 3 * time.Second
	}
	if retry > debounce {
		retry = debounce
	}
	return watchLibrary(ctx, root, debounce, retry, s.log, func() bool {
		return s.Start(ctx)
	})
}

func watchLibrary(ctx context.Context, root string, debounce, retry time.Duration, log *slog.Logger, trigger func() bool) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()

	if _, err := os.Stat(root); err != nil {
		return err
	}

	addTree := func(start string) {
		_ = filepath.WalkDir(start, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if ctx.Err() != nil {
				return filepath.SkipAll
			}
			if !d.IsDir() {
				return nil
			}
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if err := w.Add(p); err != nil {
				log.Warn("library watch: add directory", "dir", p, "err", err)
			}
			return nil
		})
	}
	addTree(root)

	relevant := func(ev fsnotify.Event) bool {
		if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) == 0 {
			return false
		}
		if hiddenLibraryPath(root, ev.Name) {
			return false
		}
		if ev.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
			if info, statErr := os.Stat(ev.Name); statErr == nil && info.IsDir() {
				return true
			}
		}
		base := filepath.Base(ev.Name)
		if strings.HasPrefix(base, ".") || strings.HasSuffix(strings.ToLower(base), ".tmp") {
			return false
		}
		if media.IsAudio(base) || media.IsImage(base) {
			return true
		}
		switch strings.ToLower(filepath.Ext(base)) {
		case ".lrc", ".ttml", ".yrc", ".yaml", ".yml":
			return true
		}
		return false
	}

	var timer *time.Timer
	var timerC <-chan time.Time
	arm := func(d time.Duration) {
		if timer == nil {
			timer = time.NewTimer(d)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(d)
		}
		timerC = timer.C
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if ev.Op&fsnotify.Create != 0 && !hiddenLibraryPath(root, ev.Name) {
				if info, statErr := os.Stat(ev.Name); statErr == nil && info.IsDir() {
					addTree(ev.Name)
				}
			}
			if relevant(ev) {
				log.Debug("library change detected", "path", ev.Name, "op", ev.Op.String())
				arm(debounce)
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			log.Warn("library watch error", "err", err)
		case <-timerC:
			timerC = nil
			if trigger() {
				log.Info("library change detected, incremental scan started")
			} else {
				// A scan or organize move is still running; keep the pending
				// change and retry shortly so it is not dropped.
				arm(retry)
			}
		}
	}
}

// hiddenLibraryPath reports whether path is inside a hidden directory (such as
// .incoming) below root, including root's hidden children themselves.
func hiddenLibraryPath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == "" {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}
