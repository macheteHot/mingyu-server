package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validKey() string {
	return base64.StdEncoding.EncodeToString(make([]byte, 32))
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"ND_ADDRESS", "ND_PORT", "ND_DATAFOLDER", "ND_BASEURL", "ND_TOKENKEY", "ND_SESSIONSECRET", "ND_DEVMODE", "ND_APPLE_APPIDS"} {
		t.Setenv(k, "")
	}
}

func TestLoadEmptyConfigDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("empty config should load with defaults: %v", err)
	}
	if cfg.DataFolder != "/data" || cfg.EffectiveAuthMode() != "builtin" || cfg.TokenKey != "" {
		t.Fatalf("defaults = %+v", cfg)
	}
	cfg.DataFolder = t.TempDir()
	if err := cfg.EnsureTokenKey(); err != nil {
		t.Fatal(err)
	}
	if cfg.TokenKey == "" {
		t.Fatal("EnsureTokenKey did not generate a key")
	}
	if _, err := os.Stat(filepath.Join(cfg.DataFolder, "token.key")); err != nil {
		t.Fatalf("token.key not persisted: %v", err)
	}
	// A second start reuses the persisted key.
	again := cfg
	again.TokenKey = ""
	if err := again.EnsureTokenKey(); err != nil || again.TokenKey != cfg.TokenKey {
		t.Fatalf("persisted token key not reused: %q vs %q err=%v", again.TokenKey, cfg.TokenKey, err)
	}
}

func TestImageCacheConfig(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ImageCache.MaxSize != "5GB" || cfg.ImageCacheMaxBytes() != 5<<30 {
		t.Fatalf("default image cache = %q (%d bytes)", cfg.ImageCache.MaxSize, cfg.ImageCacheMaxBytes())
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[ImageCache]\nMaxSize = \"10GB\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ImageCacheMaxBytes() != 10<<30 {
		t.Fatalf("override image cache = %q (%d bytes)", cfg.ImageCache.MaxSize, cfg.ImageCacheMaxBytes())
	}
	if err := os.WriteFile(path, []byte("[ImageCache]\nMaxSize = \"lots\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "ImageCache.MaxSize") {
		t.Fatalf("invalid image cache error = %v", err)
	}
}

func TestLoadDevModeAndPort(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	t.Setenv("ND_DEVMODE", "1")
	t.Setenv("ND_PORT", "8080")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DevMode || cfg.Port != 8080 {
		t.Fatalf("cfg = DevMode %v, Port %d; want true, 8080", cfg.DevMode, cfg.Port)
	}
}

func TestLoadRejectsBadPort(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	t.Setenv("ND_DEVMODE", "1")
	t.Setenv("ND_PORT", "not-a-port")

	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "ND_PORT") {
		t.Fatalf("Load with bad ND_PORT = %v, want ND_PORT error", err)
	}
}

func TestLoadRejectsBuiltinAndDevMode(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	t.Setenv("ND_DEVMODE", "1")

	path := filepath.Join(t.TempDir(), "config.toml")
	content := `[Auth]
Mode = "builtin"
RPID = "music.example.com"
Origins = ["https://music.example.com"]
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("Load with DevMode+builtin = %v, want combined error", err)
	}
}

func TestLoadRejectsAbsoluteDownloadDir(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	t.Setenv("ND_DEVMODE", "1")

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[External]\nDownloadDir = \"/music\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "DownloadDir") {
		t.Fatalf("Load with absolute DownloadDir = %v, want DownloadDir error", err)
	}
}

func TestAppDataPath(t *testing.T) {
	c := Config{
		DataFolder: "/data/library",
		External:   External{DownloadDir: ".", DataDir: "system"},
	}
	if got := c.LibraryPath(); got != "/data/library" {
		t.Fatalf("LibraryPath = %q", got)
	}
	if got := c.AppDataPath(); got != "/data/library/system" {
		t.Fatalf("AppDataPath = %q", got)
	}
	if got := c.DBPath(); got != "/data/library/system/mingyu.db" {
		t.Fatalf("DBPath = %q", got)
	}

	// The old flat layout still works.
	c.External.DataDir = ""
	if got := c.AppDataPath(); got != "/data/library" {
		t.Fatalf("flat AppDataPath = %q", got)
	}
}

func TestLoadDefaultsToBuiltinAuth(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EffectiveAuthMode() != "builtin" || !cfg.IsBuiltinAuth() {
		t.Fatalf("default auth mode = %q", cfg.EffectiveAuthMode())
	}
}

func TestLoadAPIConfigDefaultsAndOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	t.Setenv("ND_DEVMODE", "1")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.API.Enabled || !cfg.API.DocsEnabled || cfg.API.SignedMediaTTLSeconds != 3600 {
		t.Fatalf("default API config = %+v", cfg.API)
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	content := "[API]\nEnabled = false\nDocsEnabled = false\nSignedMediaTTLSeconds = 10\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.Enabled || cfg.API.DocsEnabled || cfg.API.SignedMediaTTLSeconds != 60 {
		t.Fatalf("overridden API config = %+v", cfg.API)
	}

	content = "[API]\nSignedMediaTTLSeconds = 999999\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil || cfg.API.SignedMediaTTLSeconds != 86400 {
		t.Fatalf("clamped API config = %+v, %v", cfg.API, err)
	}
}

func TestLoadTranscodeConfig(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transcode.MaxConcurrent != 5 || cfg.Transcode.DisableCache {
		t.Fatalf("default Transcode config = %+v, want MaxConcurrent 5 and DisableCache false", cfg.Transcode)
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	content := "[Transcode]\nMaxConcurrent = 4\nDisableCache = true\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transcode.MaxConcurrent != 4 || !cfg.Transcode.DisableCache {
		t.Fatalf("overridden Transcode config = %+v, want MaxConcurrent 4 and DisableCache true", cfg.Transcode)
	}

	content = "[Transcode]\nMaxConcurrent = 0\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil || cfg.Transcode.MaxConcurrent != 5 {
		t.Fatalf("zero Transcode.MaxConcurrent = %d, %v; want default 5", cfg.Transcode.MaxConcurrent, err)
	}

	content = "[Transcode]\nMaxConcurrent = 999\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil || cfg.Transcode.MaxConcurrent != 32 {
		t.Fatalf("clamped Transcode.MaxConcurrent = %d, %v; want 32", cfg.Transcode.MaxConcurrent, err)
	}
}

func TestLoadRejectsAutheliaMode(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())

	path := filepath.Join(t.TempDir(), "config.toml")
	content := "[Auth]\nMode = \"authelia\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "must be builtin, dev or demo") {
		t.Fatalf("Load with authelia mode = %v, want invalid mode error", err)
	}
}

func TestLoadDemoAuthMode(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "[Auth]\nMode = \"demo\"\n[External]\nEnabled = true\n[API]\nDocsEnabled = true\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EffectiveAuthMode() != "demo" || !cfg.IsDemoAuth() || cfg.IsBuiltinAuth() {
		t.Fatalf("auth mode = %q demo=%v builtin=%v", cfg.EffectiveAuthMode(), cfg.IsDemoAuth(), cfg.IsBuiltinAuth())
	}
	if cfg.External.Enabled {
		t.Fatalf("demo mode must force third-party sources off: %+v", cfg.External)
	}
	if cfg.API.DocsEnabled {
		t.Fatalf("demo mode must disable /api/docs/: %+v", cfg.API)
	}
}

func TestLoadLibraryWatchConfig(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LibraryWatch.Enabled || cfg.LibraryWatch.DebounceSeconds != 3 {
		t.Fatalf("default LibraryWatch = %+v", cfg.LibraryWatch)
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[LibraryWatch]\nEnabled = false\nDebounceSeconds = 999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LibraryWatch.Enabled || cfg.LibraryWatch.DebounceSeconds != 60 {
		t.Fatalf("overridden LibraryWatch = %+v", cfg.LibraryWatch)
	}
}

func TestLoadAppleAppIDs(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `[Auth]
Mode = "builtin"
RPID = "music.example.com"
Origins = ["https://music.example.com"]
AppleAppIDs = [" TEAMID1234.com.example.mingyu ", "TEAMID1234.com.example.mingyu.mac"]
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Auth.AppleAppIDs) != 2 || cfg.Auth.AppleAppIDs[0] != "TEAMID1234.com.example.mingyu" {
		t.Fatalf("AppleAppIDs = %v", cfg.Auth.AppleAppIDs)
	}

	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	t.Setenv("ND_APPLE_APPIDS", "NEWTEAM.com.example.mingyu, NEWTEAM.com.example.mingyu.mac")
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Auth.AppleAppIDs) != 2 || cfg.Auth.AppleAppIDs[0] != "NEWTEAM.com.example.mingyu" {
		t.Fatalf("env AppleAppIDs = %v", cfg.Auth.AppleAppIDs)
	}
}

func TestLoadRejectsBadAppleAppID(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	t.Setenv("ND_DEVMODE", "1")
	t.Setenv("ND_APPLE_APPIDS", "not-a-team-bundle-id")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "AppleAppIDs") {
		t.Fatalf("Load with bad AppleAppIDs = %v, want AppleAppIDs error", err)
	}
}

func TestLoadBuiltinAuthConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv("ND_TOKENKEY", validKey())
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `[Auth]
Mode = "builtin"
RPID = "music.example.com"
RPName = "Mingyu"
Origins = ["https://music.example.com:3001/"]
SessionTTLHours = 0
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EffectiveAuthMode() != "builtin" || !cfg.IsBuiltinAuth() {
		t.Fatalf("auth mode = %q builtin=%v", cfg.EffectiveAuthMode(), cfg.IsBuiltinAuth())
	}
	if len(cfg.Auth.Origins) != 1 || cfg.Auth.Origins[0] != "https://music.example.com:3001" {
		t.Fatalf("origins = %v", cfg.Auth.Origins)
	}
	if cfg.Auth.RPName != "Mingyu" || cfg.Auth.SessionTTLHours != 720 {
		t.Fatalf("auth defaults = %+v", cfg.Auth)
	}
}

func TestLoadBuiltinAuthWithoutWebAuthn(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[Auth]\nMode = \"builtin\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("builtin auth without passkey settings should load: %v", err)
	}
	path2 := filepath.Join(t.TempDir(), "config2.toml")
	if err := os.WriteFile(path2, []byte("[Auth]\nMode = \"builtin\"\nRPID = \"music.example.com\"\nOrigins = [\"music.example.com\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path2); err == nil || !strings.Contains(err.Error(), "Origins") {
		t.Fatalf("Load bad builtin origin = %v, want Origins error", err)
	}
}
