// Package config loads and validates the server configuration.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/macheteHot/mingyu-server/internal/disk"
)

type Config struct {
	Address       string `toml:"Address"`
	Port          int    `toml:"Port"`
	BaseURL       string `toml:"BaseURL"`
	DataFolder    string `toml:"DataFolder"`
	BackupKeep    int    `toml:"BackupKeep"`
	SessionSecret string `toml:"SessionSecret"`
	TokenKey      string `toml:"TokenEncryptionKey"`
	// DevMode allows username-only web login. Never enable it on a shared host.
	DevMode bool `toml:"DevMode"`

	Auth         Auth         `toml:"Auth"`
	External     External     `toml:"External"`
	API          API          `toml:"API"`
	Transcode    Transcode    `toml:"Transcode"`
	ImageCache   ImageCache   `toml:"ImageCache"`
	AudioQuality AudioQuality `toml:"AudioQuality"`
	LibraryWatch LibraryWatch `toml:"LibraryWatch"`
}

// ImageCache controls the on-disk cache for transformed image variants.
type ImageCache struct {
	// MaxSize is the disk budget for AppDataPath/cache/images. Accepts sizes
	// like 5GB, 10GB or 500MB (1024-based); default 5GB, 0 disables the cache.
	MaxSize string `toml:"MaxSize"`
}

// LibraryWatch controls the filesystem watcher that triggers incremental
// scans when new songs or sidecars appear in the library folder.
type LibraryWatch struct {
	Enabled bool `toml:"Enabled"`
	// DebounceSeconds is the quiet period after the last change before a scan
	// starts (1..60, default 3).
	DebounceSeconds int `toml:"DebounceSeconds"`
}

// AudioQuality controls the background lossless/quality detection queue.
// Detection is disabled by default and enabled from the Web admin UI.
type AudioQuality struct {
	// Workers is the number of concurrent analysis jobs (default 4).
	Workers int `toml:"Workers"`
}

// Transcode controls local-library playback transcoding.
type Transcode struct {
	// MaxConcurrent is the maximum number of simultaneous ffmpeg jobs for
	// local library transcodes (1..32, default 5).
	MaxConcurrent int `toml:"MaxConcurrent"`
	// DisableCache ignores existing transcode cache entries and starts a fresh
	// ffmpeg job for every request. Intended for testing first-play latency.
	DisableCache bool `toml:"DisableCache"`
}

// Auth configures the built-in zero-password authentication (Passkey, TOTP,
// recovery codes, invite-only registration and server-side sessions).
type Auth struct {
	// Mode is "builtin", "dev", "demo" or "" (legacy DevMode configs derive "dev").
	Mode string `toml:"Mode"`
	// RPID is the WebAuthn Relying Party ID (e.g. music.example.com).
	RPID string `toml:"RPID"`
	// RPName is shown by browsers during Passkey prompts.
	RPName string `toml:"RPName"`
	// Origins lists the allowed WebAuthn origins (full scheme://host[:port]).
	Origins []string `toml:"Origins"`
	// AppleAppIDs lists the Apple application identifiers ("TeamID.BundleID")
	// allowed to use native Passkeys for this domain. Served as the AASA file
	// at /.well-known/apple-app-site-association. Update the Team ID prefix if
	// the Apple Developer team changes.
	AppleAppIDs []string `toml:"AppleAppIDs"`
	// SessionTTLHours is the sliding lifetime of a built-in Web session (1..8760, 30d default); activity extends it.
	SessionTTLHours int `toml:"SessionTTLHours"`
}

// EffectiveAuthMode resolves the auth mode, preserving legacy configs that
// only set DevMode.
func (c Config) EffectiveAuthMode() string {
	m := strings.ToLower(strings.TrimSpace(c.Auth.Mode))
	if m != "" {
		return m
	}
	if c.DevMode {
		return "dev"
	}
	return "builtin"
}

// IsBuiltinAuth reports whether the built-in auth system is active.
func (c Config) IsBuiltinAuth() bool { return c.EffectiveAuthMode() == "builtin" }

// IsDemoAuth reports whether the fixed-credential demo login is active.
func (c Config) IsDemoAuth() bool { return c.EffectiveAuthMode() == "demo" }

// API controls the HTTP API surfaces and API documentation. All of these are
// configured in the TOML config file so deployments can switch surfaces off
// without removing code.
type API struct {
	// Enabled mounts the self-developed /api/v1 JSON client API.
	Enabled bool `toml:"Enabled"`
	// DocsEnabled mounts the public /api/docs/ OpenAPI viewer.
	DocsEnabled bool `toml:"DocsEnabled"`
	// SignedMediaTTLSeconds is the default lifetime of signed media URLs
	// (clamped to 60..86400 seconds).
	SignedMediaTTLSeconds int `toml:"SignedMediaTTLSeconds"`
	// HomeCacheTTLSeconds is the short-lived in-memory cache lifetime for the
	// per-user /api/v1/home snapshot (default 30 seconds).
	HomeCacheTTLSeconds int `toml:"HomeCacheTTLSeconds"`
}

type External struct {
	Enabled     bool   `toml:"Enabled"`
	DownloadDir string `toml:"DownloadDir"`
	// DataDir is where the database, covers and caches live, relative to
	// DataFolder. Empty keeps the legacy layout (directly under DataFolder).
	DataDir       string `toml:"DataDir"`
	MaxConcurrent int    `toml:"MaxConcurrent"`
	MinFreeSpace  string `toml:"MinFreeSpace"`
}

// LibraryPath is the single library root: the download folder. Everything the
// server has persisted lives there, and that is the whole catalog.
func (c Config) LibraryPath() string {
	return filepath.Join(c.DataFolder, c.External.DownloadDir)
}

// AppDataPath is where the database, covers, avatars and caches live.
// External.DataDir moves them into a subdirectory of the library root so the
// audio folders stay clean; empty keeps the legacy layout.
func (c Config) AppDataPath() string {
	dir := strings.TrimSpace(c.External.DataDir)
	if dir == "" || dir == "." {
		return c.DataFolder
	}
	return filepath.Join(c.DataFolder, dir)
}

func defaults() Config {
	return Config{
		BackupKeep: 3,
		Address:    "0.0.0.0",
		Port:       4533,
		DataFolder: "/data",
		Auth: Auth{
			RPName:          "Mingyu",
			SessionTTLHours: 720,
		},
		API: API{
			Enabled:               true,
			DocsEnabled:           true,
			SignedMediaTTLSeconds: 3600,
			HomeCacheTTLSeconds:   30,
		},
		External: External{
			Enabled:       true,
			DownloadDir:   "Online",
			MaxConcurrent: 5,
			MinFreeSpace:  "2GB",
		},
		Transcode: Transcode{
			MaxConcurrent: 5,
		},
		ImageCache: ImageCache{
			MaxSize: "5GB",
		},
		AudioQuality: AudioQuality{
			Workers: 4,
		},
		LibraryWatch: LibraryWatch{
			Enabled:         true,
			DebounceSeconds: 3,
		},
	}
}

// Load reads path (which may be empty) and applies environment overrides.
func Load(path string) (Config, error) {
	cfg := defaults()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("reading %s: %w", path, err)
		}
		if err := toml.Unmarshal(data, &cfg); err != nil {
			return cfg, fmt.Errorf("parsing %s: %w", path, err)
		}
	}

	if err := applyEnv(&cfg); err != nil {
		return cfg, err
	}
	cfg.normalize()

	if err := cfg.validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) error {
	if v := os.Getenv("ND_ADDRESS"); v != "" {
		cfg.Address = v
	}
	if v := os.Getenv("ND_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("ND_PORT: %w", err)
		}
		cfg.Port = n
	}
	if v := os.Getenv("ND_DATAFOLDER"); v != "" {
		cfg.DataFolder = v
	}
	if v := os.Getenv("ND_BASEURL"); v != "" {
		cfg.BaseURL = v
	}
	if v := os.Getenv("ND_TOKENKEY"); v != "" {
		cfg.TokenKey = v
	}
	if v := os.Getenv("ND_SESSIONSECRET"); v != "" {
		cfg.SessionSecret = v
	}
	if v := os.Getenv("ND_DEVMODE"); v == "1" || strings.EqualFold(v, "true") {
		cfg.DevMode = true
	}
	if v := os.Getenv("ND_APPLE_APPIDS"); v != "" {
		cfg.Auth.AppleAppIDs = strings.Split(v, ",")
	}
	return nil
}

func (c *Config) normalize() {
	if c.DataFolder == "" {
		c.DataFolder = "/data"
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	c.Address = strings.TrimSpace(c.Address)
	c.Auth.Mode = strings.ToLower(strings.TrimSpace(c.Auth.Mode))
	// Demo mode never exposes plugins. Force plugin features off even if
	// [External] Enabled = true.
	if c.EffectiveAuthMode() == "demo" {
		c.External.Enabled = false
		// Public API documentation is not exposed on demo deployments.
		c.API.DocsEnabled = false
	}
	c.Auth.RPID = strings.TrimSpace(c.Auth.RPID)
	c.Auth.RPName = strings.TrimSpace(c.Auth.RPName)
	if c.Auth.RPName == "" {
		c.Auth.RPName = "Mingyu"
	}
	c.ImageCache.MaxSize = strings.TrimSpace(c.ImageCache.MaxSize)
	if c.ImageCache.MaxSize == "" {
		c.ImageCache.MaxSize = "5GB"
	}
	if len(c.Auth.AppleAppIDs) > 0 {
		ids := make([]string, 0, len(c.Auth.AppleAppIDs))
		for _, id := range c.Auth.AppleAppIDs {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		c.Auth.AppleAppIDs = ids
	}
	if c.Auth.SessionTTLHours <= 0 {
		c.Auth.SessionTTLHours = 720
	}
	if c.Auth.SessionTTLHours < 1 {
		c.Auth.SessionTTLHours = 1
	}
	if c.Auth.SessionTTLHours > 8760 {
		c.Auth.SessionTTLHours = 8760
	}
	if c.API.SignedMediaTTLSeconds <= 0 {
		c.API.SignedMediaTTLSeconds = 3600
	}
	if c.API.SignedMediaTTLSeconds < 60 {
		c.API.SignedMediaTTLSeconds = 60
	}
	if c.API.SignedMediaTTLSeconds > 86400 {
		c.API.SignedMediaTTLSeconds = 86400
	}
	if c.API.HomeCacheTTLSeconds <= 0 {
		c.API.HomeCacheTTLSeconds = 30
	}
	if c.Transcode.MaxConcurrent <= 0 {
		c.Transcode.MaxConcurrent = 5
	}
	if c.Transcode.MaxConcurrent > 32 {
		c.Transcode.MaxConcurrent = 32
	}
	if c.AudioQuality.Workers <= 0 {
		c.AudioQuality.Workers = 4
	}
	if c.AudioQuality.Workers > 16 {
		c.AudioQuality.Workers = 16
	}
	if c.LibraryWatch.DebounceSeconds <= 0 {
		c.LibraryWatch.DebounceSeconds = 3
	}
	if c.LibraryWatch.DebounceSeconds > 60 {
		c.LibraryWatch.DebounceSeconds = 60
	}
}

func (c *Config) validate() error {
	if c.BackupKeep < 0 {
		return errors.New("BackupKeep must be nonnegative")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("invalid Port %d", c.Port)
	}
	if c.TokenKey != "" {
		key, err := base64.StdEncoding.DecodeString(c.TokenKey)
		if err != nil {
			return fmt.Errorf("TokenEncryptionKey must be base64: %w", err)
		}
		if len(key) != 32 {
			return fmt.Errorf("TokenEncryptionKey must decode to 32 bytes, got %d", len(key))
		}
	}
	mode := c.EffectiveAuthMode()
	explicitMode := strings.TrimSpace(c.Auth.Mode)
	switch mode {
	case "builtin":
		if c.DevMode && strings.EqualFold(explicitMode, "builtin") {
			return errors.New("Auth.Mode = builtin cannot be combined with DevMode")
		}
		origins := make([]string, 0, len(c.Auth.Origins))
		for _, o := range c.Auth.Origins {
			if o = strings.TrimSpace(o); o != "" {
				if !strings.HasPrefix(o, "https://") && !strings.HasPrefix(o, "http://") {
					return fmt.Errorf("Auth.Origins entry %q must start with http:// or https://", o)
				}
				origins = append(origins, strings.TrimRight(o, "/"))
			}
		}
		c.Auth.Origins = origins
	case "demo":
		if c.DevMode {
			return errors.New("Auth.Mode = demo cannot be combined with DevMode")
		}
	case "dev":
	default:
		return fmt.Errorf("invalid Auth.Mode %q: must be builtin, dev or demo", c.Auth.Mode)
	}
	for _, id := range c.Auth.AppleAppIDs {
		team, bundle, ok := strings.Cut(id, ".")
		if !ok || strings.TrimSpace(team) == "" || strings.TrimSpace(bundle) == "" || strings.ContainsAny(id, " \t\r\n/") {
			return fmt.Errorf("Auth.AppleAppIDs entry %q must be TeamID.BundleID", id)
		}
	}
	if strings.Contains(c.External.DownloadDir, "..") || strings.HasPrefix(c.External.DownloadDir, "/") {
		return errors.New("External.DownloadDir must be a relative path without ..")
	}
	if strings.Contains(c.External.DataDir, "..") || strings.HasPrefix(c.External.DataDir, "/") {
		return errors.New("External.DataDir must be a relative path without ..")
	}
	if _, err := disk.ParseSize(c.External.MinFreeSpace); err != nil {
		return fmt.Errorf("External.MinFreeSpace: %w", err)
	}
	if _, err := disk.ParseSize(c.ImageCache.MaxSize); err != nil {
		return fmt.Errorf("ImageCache.MaxSize: %w", err)
	}
	return nil
}

// MinFreeBytes is the parsed MinFreeSpace limit; 0 disables the check.
func (c Config) MinFreeBytes() int64 {
	n, _ := disk.ParseSize(c.External.MinFreeSpace)
	return n
}

// ImageCacheMaxBytes is the parsed ImageCache.MaxSize limit; 0 disables the
// cache and an empty value uses the 5GB default.
func (c Config) ImageCacheMaxBytes() int64 {
	raw := strings.TrimSpace(c.ImageCache.MaxSize)
	if raw == "" {
		raw = "5GB"
	}
	n, _ := disk.ParseSize(raw)
	return n
}

// TokenBytes returns the decoded encryption key.
func (c Config) TokenBytes() []byte {
	b, _ := base64.StdEncoding.DecodeString(c.TokenKey)
	return b
}

// EnsureSessionSecret loads a persisted secret or generates and stores one, so
// sessions survive a restart.
func (c *Config) EnsureSessionSecret() error {
	if c.SessionSecret != "" {
		return nil
	}
	path := filepath.Join(c.AppDataPath(), "session.key")
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		c.SessionSecret = strings.TrimSpace(string(b))
		return nil
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	c.SessionSecret = base64.StdEncoding.EncodeToString(buf)

	if err := os.MkdirAll(c.AppDataPath(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(c.SessionSecret), 0o600)
}

// EnsureTokenKey loads a persisted token encryption key or generates and
// stores one in AppDataPath/token.key when TokenEncryptionKey is not set.
func (c *Config) EnsureTokenKey() error {
	if strings.TrimSpace(c.TokenKey) != "" {
		return nil
	}
	path := filepath.Join(c.AppDataPath(), "token.key")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		c.TokenKey = strings.TrimSpace(string(b))
		return nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	c.TokenKey = base64.StdEncoding.EncodeToString(buf)
	if err := os.MkdirAll(c.AppDataPath(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(c.TokenKey), 0o600)
}

// DBPath is where the SQLite file lives.
func (c Config) DBPath() string {
	return filepath.Join(c.AppDataPath(), "mingyu.db")
}
