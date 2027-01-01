// Package online talks to plugin sources: search, metadata, temporary playback
// cache, download persistence, and the core-owned media pipeline.
package online

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/disk"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/netproxy"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

var (
	// cachePrefix namespaces every AI cache entry. It is derived from the prompt
	// text, so editing a prompt (and rebuilding) makes old entries invisible.
	cachePrefix = "v" + ai.PromptsFingerprint() + ":"
)

const (
	searchTTL = 10 * time.Minute
	trackTTL  = 6 * time.Hour

	// rankCap bounds how many candidates go to the model. A larger list makes
	// the model slow enough to time out, which loses both ordering and renames.
	rankCap = 12

	// HintSource marks a pseudo result that explains why a source is unusable.
	HintSource = "hint"
	HintPrefix = "hint"
)

type Track struct {
	Source   string
	Prefix   string
	ID       string
	Title    string
	Uploader string
	// Album is an optional album label for synthetic results.
	Album string
	// Description is the source description, fetched for downloads so the
	// metadata cleaner can read who actually performed a cover/compilation.
	Description string
	Duration    int
	Score       float64
	// Hint is set when this is not a real result but an explanation shown in
	// place of one (source disabled, authorization missing, ...).
	Hint       string
	NoticeCode string
	// Transient marks a hint caused by a temporary failure such as rate
	// limiting or a timeout. Transient results must not be cached, otherwise
	// the recovery attempt after the cooldown is skipped.
	Transient bool
}

func (t Track) Key() string {
	if t.Prefix == HintPrefix && t.NoticeCode != "" {
		return HintPrefix + ":" + t.ID + ":" + t.NoticeCode
	}
	if t.Prefix == "" {
		return t.ID
	}
	return t.Prefix + ":" + t.ID
}

type searchEntry struct {
	at     time.Time
	tracks []Track
}

type trackEntry struct {
	at time.Time
	t  Track
}

// downloadJob tracks one in-flight download so a play request can stream the
// file as it is written instead of downloading it a second time.
type downloadJob struct {
	mu       sync.Mutex
	dir      string // incoming directory, set before the download starts
	filePath string // final library path, set when the download finishes
	err      error
	priority bool // started by the currently playing song
	done     chan struct{}
}

func newDownloadJob() *downloadJob {
	return &downloadJob{done: make(chan struct{})}
}

func (j *downloadJob) setDir(dir string) {
	j.mu.Lock()
	j.dir = dir
	j.mu.Unlock()
}

func (j *downloadJob) setResult(path string, err error) {
	j.mu.Lock()
	j.filePath = path
	j.err = err
	j.mu.Unlock()
}

// snapshot returns the current directory and whether the download has ended.
// A reader that observed done must call result to read the final path safely.
func (j *downloadJob) snapshot() (dir string, done bool) {
	j.mu.Lock()
	dir = j.dir
	j.mu.Unlock()
	select {
	case <-j.done:
		return dir, true
	default:
		return dir, false
	}
}

func (j *downloadJob) result() (string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.filePath, j.err
}

func (j *downloadJob) setPriority(priority bool) {
	j.mu.Lock()
	if priority {
		j.priority = true
	}
	j.mu.Unlock()
}

func (j *downloadJob) isPriority() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.priority
}

type downloadRequest struct {
	key    string
	prefix string
	id     string
	job    *downloadJob
}

type Service struct {
	fmRunning     sync.Map
	fmCacheQueued sync.Map
	fmSlot        chan struct{}
	cfg           config.External
	dataDir       string
	libraryDir    string
	minFree       int64
	log           *slog.Logger
	scanner       *scanner.Scanner
	ai            *ai.Service
	store         *store.Store
	lyrics        *lyric.Service
	transcoder    *transcode.Service

	sources  map[string]*Chain
	byPrefix map[string]*Chain

	pluginMu       sync.RWMutex
	pluginRuntimes map[string]*pluginRuntime
	pluginOrder    []string
	pluginKey      []byte

	searchMu        sync.Mutex
	searchCache     map[string]searchEntry
	trackMu         sync.Mutex
	trackCache      map[string]trackEntry
	shareMu         sync.Mutex
	shareCache      map[string]shareCacheEntry
	dlMu            sync.Mutex
	jobs            map[string]*downloadJob
	dlHigh          []*downloadRequest
	dlNormal        []*downloadRequest
	dlRunning       int
	dlConcurrency   int
	cacheDir        string
	cacheMu         sync.Mutex
	cacheJobs       map[string]*playbackCacheJob
	prepareJobs     map[string]*playbackPrepareJob
	remoteProbeMu   sync.Mutex
	remoteProbes    map[string]remoteProbeEntry
	coverMu         sync.Mutex
	coverJobs       map[string]*onlineCoverJob
	coverRefs       map[string]onlineCoverRef
	coverRefsLoaded bool

	cooldownMu sync.Mutex
	cooldown   map[string]time.Time
	throttle   *searchThrottle

	rankMu      sync.Mutex
	rankPending map[string]bool

	// searchHandlers is the ordered search plugin pipeline (see search.go).
	searchHandlers []SearchHandler

	cleanMu           sync.Mutex
	cleanRunning      bool
	cleanTotal        int
	cleanDone         int
	lastCleanAt       time.Time
	lastCleanCount    int
	lastCleanError    string
	onCleanDone       func()
	cleanCfgMu        sync.Mutex
	cleanNotify       chan struct{}
	artistCoverNotify chan struct{}
	albumCoverNotify  chan struct{}
	cleanActive       map[string]bool

	previewMu sync.Mutex
	previews  map[string]pendingCleanPreview

	avatarMu           sync.Mutex
	avatarPreviews     map[string]pendingArtistAvatarPreview
	artistCoverMu      sync.Mutex
	albumCoverMu       sync.Mutex
	albumCoverPreviews map[string]pendingAlbumCoverPreview
}

func New(cfg config.External, dataDir, libraryDir string, st *store.Store, aiSvc *ai.Service, sc *scanner.Scanner, lyrics *lyric.Service, log *slog.Logger) *Service {
	// Bound concurrent downloads across plugin sources.
	concurrency := cfg.MaxConcurrent
	if concurrency <= 0 {
		concurrency = 5
	}
	if concurrency > 32 {
		concurrency = 32
	}
	minFree, _ := disk.ParseSize(cfg.MinFreeSpace)
	s := &Service{
		dlConcurrency:     concurrency,
		cfg:               cfg,
		fmSlot:            make(chan struct{}, 1),
		dataDir:           dataDir,
		libraryDir:        libraryDir,
		minFree:           minFree,
		log:               log,
		scanner:           sc,
		ai:                aiSvc,
		store:             st,
		lyrics:            lyrics,
		sources:           map[string]*Chain{},
		byPrefix:          map[string]*Chain{},
		pluginRuntimes:    map[string]*pluginRuntime{},
		searchCache:       map[string]searchEntry{},
		trackCache:        map[string]trackEntry{},
		shareCache:        map[string]shareCacheEntry{},
		jobs:              map[string]*downloadJob{},
		cacheDir:          filepath.Join(dataDir, "cache"),
		cacheJobs:         map[string]*playbackCacheJob{},
		prepareJobs:       map[string]*playbackPrepareJob{},
		remoteProbes:      map[string]remoteProbeEntry{},
		coverJobs:         map[string]*onlineCoverJob{},
		coverRefs:         map[string]onlineCoverRef{},
		cooldown:          map[string]time.Time{},
		throttle:          newSearchThrottle(),
		rankPending:       map[string]bool{},
		cleanNotify:       make(chan struct{}, 1),
		artistCoverNotify: make(chan struct{}, 1),
		albumCoverNotify:  make(chan struct{}, 1),
	}
	// Load HTTP plugins. A plugin that fails to start is skipped; it never
	// prevents the core from starting.
	if st != nil {
		s.ReloadPlugins(context.Background())
	}

	// The search pipeline is an ordered list of plugins: each one either
	// declines (not its query) or returns tracks plus whether to stop.
	s.searchHandlers = []SearchHandler{
		s.searchRefPlugin,
		s.searchTextPlugin,
	}
	return s
}

// SetTranscoder wires the shared local transcode cache so plugin playback can
// reuse its progressive streaming and concurrency limit.
func (s *Service) SetTranscoder(tr *transcode.Service) {
	if s != nil {
		s.transcoder = tr
	}
}

func (s *Service) Enabled() bool { return s.cfg.Enabled }

// proxyForSource returns the configured proxy URL for one source.
func (s *Service) proxyForSource(ctx context.Context, name string) string {
	if s == nil || name == "" {
		return ""
	}
	return sourcecfg.ProxyFor(ctx, s.store, name)
}

// httpClientForSource builds a client that routes this source's direct HTTP
// requests (thumbnails, cover downloads) through its proxy.
func (s *Service) httpClientForSource(ctx context.Context, name string, timeout time.Duration) *http.Client {
	return netproxy.ClientOrEnv(s.proxyForSource(ctx, name), timeout)
}

// SourceLyrics asks the source that owns a track for lyrics it ships itself.
// Sources without the capability return an error; the lyric service then falls
// back to configured plugin sources, so callers should treat it as a miss, not a
// failure.
func (s *Service) SourceLyrics(ctx context.Context, originType, originID, songID string) (string, error) {
	chain := s.sources[originType]
	if chain == nil {
		return "", fmt.Errorf("未知来源 %s", originType)
	}
	var errs []error
	for _, b := range chain.backends {
		lp, ok := b.(LyricProvider)
		if !ok {
			continue
		}
		text, err := lp.Lyrics(ctx, originID, songID)
		if err == nil && strings.TrimSpace(text) != "" {
			return text, nil
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
		}
	}
	if len(errs) == 0 {
		return "", fmt.Errorf("%s 不提供歌词", originType)
	}
	return "", errors.Join(errs...)
}
