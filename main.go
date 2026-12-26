// Command mingyu-server is a self-hosted music server for local and online
// tracks.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/macheteHot/mingyu-server/internal/aasa"
	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/apidocs"
	"github.com/macheteHot/mingyu-server/internal/apiv1"
	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/authn"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/lyricgen"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
	"github.com/macheteHot/mingyu-server/internal/web"
)

func scheduleBackup(ctx context.Context, st *store.Store, dir string, keep int, log *slog.Logger) {
	for keep > 0 {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, now.Location())
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		path, err := st.Backup(ctx, dir, keep)
		if err != nil {
			log.Error("daily SQLite backup failed", "err", err)
		} else {
			log.Info("daily SQLite backup", "path", path)
		}
	}
}

// scheduleClean runs the metadata cleanup once a day at 04:00 and skips it when
// nothing is pending.
func scheduleClean(ctx context.Context, on *online.Service, log *slog.Logger) {
	for {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), 4, 0, 0, 0, now.Location())
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		status := on.CleanStatus(context.Background())
		if status.Pending == 0 {
			log.Info("daily cleanup skipped, nothing pending")
			continue
		}
		log.Info("daily cleanup starting", "pending", status.Pending)
		on.StartClean()
	}
}

// scheduleScan rescans the library every day at 03:00 local time. It picks up
// files copied or removed outside the server; downloads already trigger their
// own rescan.
func scheduleScan(ctx context.Context, sc *scanner.Scanner, log *slog.Logger) {
	for {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, now.Location())
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		if sc.StartStaged(context.Background()) {
			log.Info("daily staged scan started")
		} else {
			log.Info("daily staged scan skipped, a scan is already running")
		}
	}
}

// scheduleLyrics runs one lyric sweep a day at 05:00. The worker inside the
// lyric service also drains the queue every few minutes; this catches tracks
// that were never queued, for example a library that predates lyrics.
func scheduleLyrics(ctx context.Context, lyr *lyric.Service, log *slog.Logger) {
	for {
		now := time.Now()
		next := time.Date(now.Year(), now.Month(), now.Day(), 5, 0, 0, 0, now.Location())
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		if lyr.StartBackfill(ctx, false) {
			log.Info("daily lyric backfill started")
		} else {
			log.Info("daily lyric backfill skipped, a run is already in progress")
		}
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// migrateLegacyDB renames the pre-rename SQLite file once on startup so
// existing deployments keep their library/users/tokens.
func migrateLegacyDB(path string) error {
	if _, err := os.Stat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	legacy := filepath.Join(filepath.Dir(path), "online-music.db")
	if _, err := os.Stat(legacy); err != nil {
		return nil
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		old := legacy + suffix
		if _, err := os.Stat(old); err != nil {
			continue
		}
		if err := os.Rename(old, path+suffix); err != nil {
			return fmt.Errorf("migrating legacy database: %w", err)
		}
	}
	return nil
}

func printRecoveryCodes(username string, codes []string) {
	fmt.Printf("Recovery codes for %s (shown once, store them safely):\n", username)
	for _, code := range codes {
		fmt.Println(code)
	}
}

func run() error {
	cfgPath := flag.String("config", "", "path to the TOML config file (optional)")
	backupDir := flag.String("backup", "", "save a SQLite snapshot in this directory and exit")
	restore := flag.String("restore", "", "restore a snapshot to an absent database (server stopped) and exit")
	authBootstrap := flag.String("auth-bootstrap", "", "create an admin user and print one-time recovery codes, then exit")
	authReset := flag.String("auth-reset", "", "replace a user's recovery codes and revoke all sessions, then exit")
	flag.Parse()
	if (*backupDir != "" || *restore != "") && (*authBootstrap != "" || *authReset != "" || (*backupDir != "" && *restore != "")) {
		return errors.New("run backup, restore and account maintenance separately")
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	dbPath := cfg.DBPath()
	if *restore != "" {
		return store.RestoreBackup(context.Background(), *restore, dbPath)
	}
	if *backupDir != "" {
		return store.BackupFile(context.Background(), dbPath, *backupDir)
	}
	if err := cfg.EnsureSessionSecret(); err != nil {
		return fmt.Errorf("preparing session secret: %w", err)
	}
	if err := cfg.EnsureTokenKey(); err != nil {
		return fmt.Errorf("preparing token encryption key: %w", err)
	}

	level := slog.LevelInfo
	devMode := cfg.EffectiveAuthMode() == "dev"
	if devMode {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	if devMode {
		log.Warn("DevMode is enabled: anyone on the network can log in by typing a username")
	}
	if cfg.IsDemoAuth() {
		log.Warn("Demo auth mode is enabled: Web login uses the fixed account user / 123456 and administrator logins are disabled")
	}

	if err := migrateLegacyDB(dbPath); err != nil {
		return err
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	log.Info("using SQLite store", "path", dbPath)
	defer st.Close()
	if *authBootstrap != "" || *authReset != "" {
		cliAuth, err := authn.New(st, cfg, log)
		if err != nil {
			return err
		}
		ctx := context.Background()
		if *authBootstrap != "" {
			username := strings.TrimSpace(*authBootstrap)
			if username == "" {
				return errors.New("-auth-bootstrap requires a username")
			}
			if _, err := st.UserByUsername(ctx, username); err == nil {
				return fmt.Errorf("user %q already exists; use -auth-reset %s", username, username)
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			u, err := cliAuth.NewUserForCLI(ctx, username, true)
			if err != nil {
				return err
			}
			codes, err := cliAuth.ReleaseRecoveryCodes(ctx, u.ID)
			if err != nil {
				return err
			}
			printRecoveryCodes(username, codes)
			return nil
		}
		username := strings.TrimSpace(*authReset)
		if username == "" {
			return errors.New("-auth-reset requires a username")
		}
		userID, err := cliAuth.UserIDByUsername(ctx, username)
		if err != nil {
			return fmt.Errorf("user %q: %w", username, err)
		}
		codes, err := cliAuth.ReleaseRecoveryCodes(ctx, userID)
		if err != nil {
			return err
		}
		if err := cliAuth.RevokeAllSessions(ctx, userID); err != nil {
			return err
		}
		printRecoveryCodes(username, codes)
		return nil
	}
	if err := st.BackfillAliases(context.Background()); err != nil {
		return fmt.Errorf("backfilling aliases: %w", err)
	}

	libPath := cfg.LibraryPath()
	if err := os.MkdirAll(libPath, 0o755); err != nil {
		return fmt.Errorf("creating library folder: %w", err)
	}
	if err := st.SyncLibraries(context.Background(), []store.LibrarySpec{{Name: "Online", Path: libPath}}); err != nil {
		return fmt.Errorf("syncing library: %w", err)
	}

	authSvc := auth.New(st, cfg.TokenBytes())
	coversDir := libraryfs.CoversDir(cfg.AppDataPath())
	lyr := lyric.New(st, libPath, log)
	lyr.SetLrclibLocalDB(filepath.Join(cfg.AppDataPath(), "lrclib.sqlite3"))
	lyr.ReloadPlugins(context.Background())
	sc := scanner.New(st, cfg.AppDataPath(), log, lyr)
	// Covers written before cover_kind existed are classified once, so a
	// placeholder can be replaced by real artwork later.
	go sc.ClassifyCovers(context.Background())
	// Collaboration and compilation credits used to split one album into a row
	// per singer; re-index those tracks once so the catalog merges.
	go sc.RepairDuplicateAlbums(context.Background())
	// Fill track.codec so an ALAC file inside an .m4a is not sent as playable.
	go sc.BackfillCodecs(context.Background())
	aiSvc := ai.New(st, cfg.TokenBytes(), log)
	lyricGen := lyricgen.New(st, cfg.TokenBytes(), log)
	on := online.New(cfg.External, cfg.AppDataPath(), libPath, st, aiSvc, sc, lyr, log)
	lyr.SetSourceFetcher(on.SourceLyrics)
	lyr.SetTranslator(lyric.NewAITranslator(aiSvc))
	transcoder := transcode.New(filepath.Join(cfg.AppDataPath(), "transcode"), log)

	var apiV1 http.Handler
	if cfg.API.Enabled {
		apiV1 = apiv1.NewServer(st, authSvc, log, sc, on, lyr, transcoder, libPath, coversDir, st, cfg)
	} else {
		log.Info("/api/v1 API disabled by config")
	}

	webSrv, err := web.New(cfg, st, authSvc, sc, aiSvc, on, lyr, libPath, transcoder, log)
	if err != nil {
		return err
	}
	webSrv.SetLyricGenerator(lyricGen)
	// A scraped download should leave .incoming on its own: cleanup rewrites the
	// tags, its rescan refreshes the rows, then the download-only organizer
	// moves the file into <Artist>/<Album>/.
	on.SetCleanDone(webSrv.StartOrganizeDownloads)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.Handle("GET "+aasa.AppleAppSiteAssociationPath, aasa.Handler(cfg.Auth.AppleAppIDs))
	if apiV1 != nil {
		mux.Handle("/api/v1/", apiV1)
	}
	if cfg.API.DocsEnabled && !cfg.IsDemoAuth() {
		mux.Handle("/api/docs/", apidocs.Handler())
	}
	mux.Handle("/api/admin/", webSrv)
	mux.Handle("/plugins/", webSrv)
	mux.Handle("GET /logout", webSrv)

	srv := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", cfg.Address, cfg.Port),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Index whatever is already on disk. This is cheap for a download folder and
	// means the catalog is correct right after a restart.
	sc.Start(context.Background())

	go scheduleBackup(ctx, st, filepath.Join(cfg.AppDataPath(), "backups"), cfg.BackupKeep, log)
	go scheduleClean(ctx, on, log)
	go webSrv.RunAutoOrganize(ctx)
	go scheduleScan(ctx, sc, log)
	go scheduleLyrics(ctx, lyr, log)
	go on.RunFM(ctx)
	go on.RunPlaybackCache(ctx)
	go on.RunArtistCovers(ctx)
	go lyr.RunHighPrecision(ctx, lyricGen)
	lyr.Start(ctx)

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr, "data", cfg.AppDataPath(), "library", libPath,
			"auth", cfg.EffectiveAuthMode())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}
