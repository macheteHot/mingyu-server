package apiv1

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/authn"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/imagetransform"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

const (
	ServerName    = "Mingyu Server"
	ServerVersion = "1.0.3"
	APIVersion    = "v1"
)

// Server is the self-contained /api/v1 implementation.
type Server struct {
	cfg         config.Config
	store       *store.Store
	auth        *auth.Service
	authn       *authn.Service
	log         *slog.Logger
	scanner     *scanner.Scanner
	online      *online.Service
	lyrics      *lyric.Service
	transcoder  *transcode.Service
	libraryRoot string
	coversDir   string
	avatarsDir  string
	events      PlaybackEventStore
	mediaSecret []byte
	stats       statsCache
	home        homeSnapshotCache
	update      updateChecker

	handoffLimiter appHandoffLimiter
}

func NewServer(st *store.Store, a *auth.Service, log *slog.Logger, sc *scanner.Scanner, on *online.Service, lyr *lyric.Service, tr *transcode.Service, libraryRoot, coversDir string, events PlaybackEventStore, cfg config.Config) *Server {
	if log == nil {
		log = slog.Default()
	}
	if events == nil && st != nil {
		events = st
	} else if events == nil {
		events = NewMemoryEventStore()
	}
	secret := []byte("insecure-apiv1-test-media-secret")
	if a != nil {
		if key := a.MediaSigningKey(); len(key) > 0 {
			secret = key
		}
	}
	authnSvc, err := authn.New(st, cfg, log)
	if err != nil {
		log.Warn("initializing built-in auth", "err", err)
		authnSvc = nil
	}
	s := &Server{
		cfg:         cfg,
		store:       st,
		auth:        a,
		authn:       authnSvc,
		log:         log,
		scanner:     sc,
		online:      on,
		lyrics:      lyr,
		transcoder:  tr,
		libraryRoot: libraryRoot,
		coversDir:   coversDir,
		avatarsDir:  libraryfs.AvatarsDir(filepath.Dir(coversDir)),
		events:      events,
		mediaSecret: secret,
		update:      newUpdateChecker(DefaultUpdateFeedURL),
	}
	return s
}

// Handler returns the /api/v1 HTTP handler with all routes from the shared
// route metadata registry registered on a Go 1.22 ServeMux.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, spec := range s.routes() {
		if spec.Handler == nil {
			continue
		}
		spec := spec
		mux.HandleFunc(routeMuxPattern(spec), func(w http.ResponseWriter, r *http.Request) {
			spec.Handler(s, w, r)
		})
	}
	mux.HandleFunc("/", s.handleNotFound)
	return imagetransform.MiddlewareWithCacheLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			p := r.URL.Path
			if strings.HasPrefix(p, "/api/v1/songs") || strings.HasPrefix(p, "/api/v1/albums") ||
				strings.HasPrefix(p, "/api/v1/artists") || strings.HasPrefix(p, "/api/v1/genres") {
				w.Header().Set("Cache-Control", "private, no-cache")
			}
		}
		mux.ServeHTTP(withErrorLanguage(w, r), r)
	}), imagetransform.CacheDir(s.cfg.AppDataPath()), s.cfg.ImageCacheMaxBytes())
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Handler().ServeHTTP(w, r)
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, CodeNotFound, "Endpoint not found", nil)
}

func (s *Server) handleServerInfo(w http.ResponseWriter, r *http.Request) {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	loginURL := "/"
	if base != "" {
		loginURL = base + "/"
	}
	onlineEnabled := s.online != nil && s.online.Enabled()
	aiEnabled := s.online != nil && s.online.AIEnabled(r.Context())
	highPrecisionEnabled := s.store != nil && s.store.HighPrecisionConfigured(r.Context())
	mode := s.cfg.EffectiveAuthMode()
	builtin := mode == "builtin" && s.authn != nil && s.authn.Enabled()
	methods := []string{"bearer", "apiKey", "webSession"}
	if builtin {
		methods = []string{"passkey", "totp", "recovery", "webSession", "bearer", "apiKey"}
		loginURL = base + "/"
	}
	demo := mode == "demo"
	if demo {
		methods = []string{"password", "webSession", "bearer", "apiKey"}
		loginURL = base + "/"
	}
	info := ServerInfo{
		Name:    ServerName,
		Version: ServerVersion,
		API:     APIInfo{Version: APIVersion},
		Capabilities: Capabilities{
			Online:              onlineEnabled,
			AI:                  aiEnabled,
			AudioRecognition:    highPrecisionEnabled,
			HighPrecisionLyrics: highPrecisionEnabled,
			Transcoding:         s.transcoder != nil,
			ShareResolve:        true,
			SignedMediaURLs:     true,
		},
		Auth: AuthInfo{
			Methods:             methods,
			Mode:                mode,
			Builtin:             builtin,
			RegistrationEnabled: builtin,
			InviteRequired:      builtin,
			PasskeyEnabled:      builtin && s.authn.WebAuthnEnabled(),
			TOTPEnabled:         builtin,
			RecoveryEnabled:     builtin,
			AppHandoff:          true,
			DevMode:             s.cfg.DevMode || mode == "dev",
			DemoMode:            demo,
			LoginURL:            loginURL,
		},
		Update: s.serverUpdate(r.Context()),
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) validVirtualSongID(ctx context.Context, id string) bool {
	if _, ok := s.lookupPluginTrack(ctx, id); ok {
		return true
	}
	if s.online == nil || !s.online.Enabled() {
		return false
	}
	prefix, _, ok := s.online.ParseRef(id)
	return ok && prefix != online.HintPrefix
}

// resolveTrack resolves a local track id, or a virtual online id (prefix:id)
// to its indexed library row. Tracks still awaiting metadata cleanup remain
// directly addressable by their stable id (detail, playback, processing and
// favorites mutation) so clients can follow a saved temporary song into the
// library; list/search surfaces still filter them out until cleanup locks them.
func (s *Server) resolveTrack(ctx context.Context, id string) (*store.Track, bool) {
	id = strings.TrimSpace(id)
	if id == "" || s.store == nil {
		return nil, false
	}
	if t, err := s.store.Track(ctx, id); err == nil {
		return t, true
	}
	if s.online != nil && s.online.Enabled() {
		if prefix, sourceID, ok := s.online.ParseRef(id); ok {
			if name, found := s.online.SourceName(prefix); found {
				if t, err := s.store.TrackByOrigin(ctx, name, sourceID); err == nil {
					return t, true
				}
			}
		}
	}
	return nil, false
}

// hiddenLocalTrack reports whether id belongs to a local track row that has
// not finished metadata cleanup yet. Such rows stay out of list/search
// projections and must not be resurrected as temporary online songs.
func (s *Server) hiddenLocalTrack(ctx context.Context, id string) bool {
	if s.store == nil || strings.TrimSpace(id) == "" {
		return false
	}
	t, err := s.store.Track(ctx, id)
	return err == nil && !t.Locked
}

func (s *Server) hiddenLocalOrigin(ctx context.Context, sourceName, remoteID string) bool {
	if s.store == nil || strings.TrimSpace(sourceName) == "" || strings.TrimSpace(remoteID) == "" {
		return false
	}
	t, err := s.store.TrackByOrigin(ctx, sourceName, remoteID)
	return err == nil && !t.Locked
}
