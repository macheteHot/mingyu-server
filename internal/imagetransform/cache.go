package imagetransform

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCacheMaxBytes is the default disk limit for transformed image
	// variants. Deployments can override it with [ImageCache] MaxSize.
	DefaultCacheMaxBytes int64 = 5 << 30
	variantCleanupPeriod       = time.Hour
	variantTempTTL             = time.Hour
)

// CacheDir returns the on-disk directory for transformed image variants under
// the application data folder.
func CacheDir(appDataPath string) string {
	if strings.TrimSpace(appDataPath) == "" {
		return ""
	}
	return filepath.Join(appDataPath, "cache", "images")
}

type cacheState struct {
	mu          sync.Mutex
	lastCleanup time.Time
}

var cacheStates sync.Map // dir -> *cacheState

func stateFor(dir string) *cacheState {
	if v, ok := cacheStates.Load(dir); ok {
		return v.(*cacheState)
	}
	v, _ := cacheStates.LoadOrStore(dir, &cacheState{})
	return v.(*cacheState)
}

func variantKey(data []byte, sourceFormat string, opts Options) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "mingyu-image-v1\n%s\n%d\n%d\n%s\n", sourceFormat, opts.Width, opts.Height, opts.Format)
	_, _ = h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func cacheEntryPath(dir, key, ext string) string {
	return filepath.Join(dir, key+"."+ext)
}

func cacheGet(dir, key, ext string) ([]byte, bool) {
	if dir == "" || key == "" || ext == "" {
		return nil, false
	}
	path := cacheEntryPath(dir, key, ext)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	// Refresh mtime so cleanup evicts truly cold variants first.
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	return data, true
}

func cachePut(dir, key, ext string, data []byte, maxBytes int64) {
	if dir == "" || key == "" || ext == "" || len(data) == 0 || maxBytes <= 0 {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".image-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, cacheEntryPath(dir, key, ext)); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	maybeCleanup(dir, maxBytes)
}

func maybeCleanup(dir string, maxBytes int64) {
	st := stateFor(dir)
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	if !st.lastCleanup.IsZero() && now.Sub(st.lastCleanup) < variantCleanupPeriod {
		return
	}
	st.lastCleanup = now
	cleanupVariantDir(dir, now, maxBytes)
}

func cleanupVariantDir(dir string, now time.Time, maxBytes int64) {
	if maxBytes <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type cachedFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	files := make([]cachedFile, 0, len(entries))
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if strings.HasPrefix(entry.Name(), ".image-") && strings.HasSuffix(entry.Name(), ".tmp") {
			if now.Sub(info.ModTime()) > variantTempTTL {
				_ = os.Remove(path)
			}
			continue
		}
		files = append(files, cachedFile{path: path, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= maxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
}
