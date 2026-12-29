// Package spectrogram renders and caches log-frequency spectrogram PNGs for
// library audio files with ffmpeg.
package spectrogram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
)

const (
	cacheTTL      = 24 * time.Hour
	cacheMaxBytes = 512 << 20
)

var mu sync.Mutex

func safeID(trackID string) string {
	return strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_").Replace(trackID)
}

// RemoveTrack deletes every cached spectrogram of one track, used when its
// audio file is replaced or the track is deleted.
func RemoveTrack(dataPath, trackID string) {
	dir := filepath.Join(dataPath, "cache", "spectrogram")
	prefix := safeID(trackID) + "."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}

// cleanup removes expired entries, other cached versions of the same track,
// and the oldest files when the cache exceeds its size cap.
func cleanup(dir, trackPrefix, keepName string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type cachedFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	now := time.Now()
	files := make([]cachedFile, 0, len(entries))
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".png") {
			if strings.HasPrefix(entry.Name(), ".spectrogram-") {
				if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > time.Hour {
					_ = os.Remove(filepath.Join(dir, entry.Name()))
				}
			}
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if entry.Name() != keepName && trackPrefix != "" && strings.HasPrefix(entry.Name(), trackPrefix) {
			_ = os.Remove(path)
			continue
		}
		if now.Sub(info.ModTime()) > cacheTTL {
			_ = os.Remove(path)
			continue
		}
		files = append(files, cachedFile{path: path, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= cacheMaxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files {
		if total <= cacheMaxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
}

// Serve renders (or reuses a cached) log-frequency spectrogram PNG for
// audioPath and writes it to w. dataPath is the application data folder.
// meta is burned into a header above the spectrogram and participates in the
// cache key so metadata changes regenerate the image.
func Serve(w http.ResponseWriter, r *http.Request, dataPath, trackID, audioPath string, meta Metadata) error {
	info, err := os.Stat(audioPath)
	if err != nil || info.IsDir() {
		if err == nil {
			err = os.ErrInvalid
		}
		return err
	}
	cacheDir := filepath.Join(dataPath, "cache", "spectrogram")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	id := safeID(trackID)
	cachePath := filepath.Join(cacheDir, fmt.Sprintf("%s.%d.%s.png", id, info.ModTime().UnixNano(), meta.key()))

	mu.Lock()
	if _, statErr := os.Stat(cachePath); statErr != nil {
		tmp, err := os.CreateTemp(cacheDir, ".spectrogram-*.png")
		if err != nil {
			mu.Unlock()
			return err
		}
		tmpPath := tmp.Name()
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		cmdCtx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		cmd := exec.CommandContext(cmdCtx, "ffmpeg", "-v", "error", "-y",
			"-i", audioPath,
			"-lavfi", "showspectrumpic=s=2800x1300:legend=1:scale=log",
			"-frames:v", "1", tmpPath)
		out, runErr := cmd.CombinedOutput()
		cancel()
		if runErr != nil {
			_ = os.Remove(tmpPath)
			mu.Unlock()
			return fmt.Errorf("ffmpeg: %w: %s", runErr, strings.TrimSpace(string(out)))
		}
		if raw, readErr := os.ReadFile(tmpPath); readErr == nil {
			if labeled := annotateSpectrogram(raw, meta); !bytes.Equal(labeled, raw) {
				if writeErr := os.WriteFile(tmpPath, labeled, 0o600); writeErr != nil {
					_ = os.Remove(tmpPath)
					mu.Unlock()
					return writeErr
				}
			}
		}
		if err := os.Rename(tmpPath, cachePath); err != nil {
			_ = os.Remove(tmpPath)
			mu.Unlock()
			return err
		}
	}
	mu.Unlock()
	cleanup(cacheDir, id+".", filepath.Base(cachePath))

	f, err := os.Open(cachePath)
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-cache")
	return media.ServeFile(w, r, f, filepath.Base(cachePath), "image/png")
}

// IsMissing reports whether err means the audio file does not exist.
func IsMissing(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrInvalid)
}
