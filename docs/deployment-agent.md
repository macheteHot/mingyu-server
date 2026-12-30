# Agent deployment runbook

Deterministic deployment instructions for an AI agent. Human-oriented guide:
[deployment-human.md](deployment-human.md).

## Goal

Deploy the Mingyu Server **backend** as the core binary (directly or through the
supplied `docker-compose.yml`), and host the static Web SPA separately:

- backend bundle: `mingyu-server-linux-amd64.tar.gz` or
  `mingyu-server-linux-arm64.tar.gz` from GitHub Releases (contains
  `mingyu-server`, `docker-compose.yml`, `deploy/entrypoint.sh`,
  `config.example.toml`, `LICENSE`), or built locally with `make server-linux`,
- frontend assets: `web/dist/` (from the release `mingyu-web.tar.gz` or `make web`),
- checksums: `SHA256SUMS` from the release; the release tag (for example `v1.0.0`)
  must match `ServerVersion`,
- Compose runs the Alpine base image, mounts `./mingyu-server` and installs
  ffmpeg/curl inside the container at startup; no prebuilt or pulled Mingyu
  image is published,
- host publishes `127.0.0.1:4533`; Caddy/nginx serves `web/dist/` and proxies
  `/api/*`, `/healthz`, `/logout` and `/.well-known/*` to it,
- SQLite on persistent local storage,
- an empty `config.toml` is valid (`DataFolder=/data`, `Auth.Mode=builtin`,
  `session.key`/`token.key` auto-generated).

The minimal deployment needs the release backend bundle (or equivalent local
build) and static files from `web/dist/`, plus `config.toml` in the deployment
directory. Audio sources, lyrics and metadata are provided by the first-party
`mingyu-plugin` services (each must serve `/v1/manifest` and `/v1/health`;
plugin base URL may include a path prefix but has no `/v1` suffix).

## Rules

1. Never commit or print secrets: `config.toml`, `data/`, databases, cookies,
   recovery codes, API keys or tokens.
2. Keep host port `4533` on loopback or a private network only; do not expose
   the backend directly to the public internet.
3. Use `Auth.Mode = "builtin"` on shared hosts; `DevMode` is local-only and
   `demo` is only for deliberate public demos.
4. Never delete or overwrite existing `data/`, `config.toml`, database files,
   cookies or library files without a backup and explicit consent.
5. Run one server process per SQLite file on local storage (not SMB/NFS).
6. Stop the container/service before `-auth-bootstrap`, `-auth-reset`, `-restore`,
   database replacement.
7. Do not hand-edit generated docs (`docs/api-v1.md`, `docs/openapi.yaml`,
   `internal/apidocs/openapi.json`); run `make docs` instead.
8. If target host, domain, data path, existing music folder or TLS method is
   unknown, ask; do not invent credentials or endpoints. In particular, ask the
   user to confirm the existing music host path and relative `DownloadDir` /
   optional `DataDir` before editing mounts or config.
9. The LRCLIB offline SQLite dump is a large download. Ask the user for explicit
   confirmation before downloading or installing it; if declined, skip it and
   continue with the configured lyric plugins.
10. Do not build or publish a Mingyu Docker image; use the GitHub Release
    per-architecture runtime bundle and Compose file.
11. The release tag must match `ServerVersion` (`v1.0.0` ↔ `1.0.0`); verify
    `SHA256SUMS` after downloading release assets.

## Inputs

- Target host/repository path, public HTTPS URL, external reverse-proxy method.
- Core binary (`linux/amd64`/`linux/arm64`) or source checkout able to build it.
- Frontend `web/dist/` or release archive.
- `DataFolder`, whether to use an existing music folder (ask for the confirmed
  host path and relative `DownloadDir` / optional `DataDir`).
- Whether the user wants the large offline LRCLIB dump installed (ask first).
- Fresh install vs upgrade; admin username if fresh.

## Procedure

### 1. Preflight

```bash
docker --version
docker compose version
df -h .
```

Determine the host architecture (`uname -m`: x86_64 → amd64, aarch64/arm64 →
arm64), then download the matching release bundle, `mingyu-web.tar.gz` and
`SHA256SUMS`, verify and extract the bundle into the deployment directory:

```bash
VERSION=v1.0.0
ARCH=amd64   # choose amd64 or arm64 from uname -m
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-server-linux-${ARCH}.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-web.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/SHA256SUMS"
sha256sum -c SHA256SUMS
mkdir -p mingyu-server && tar -xzf "mingyu-server-linux-${ARCH}.tar.gz" -C mingyu-server
cd mingyu-server
cp config.example.toml config.toml
```

The bundle contains `./mingyu-server`, `docker-compose.yml`,
`deploy/entrypoint.sh`, `deploy/Dockerfile` and `config.example.toml`. When building from a source
checkout instead, run `make server-linux` and ensure both
`mingyu-server` and `deploy/entrypoint.sh` are executable. Confirm outbound
HTTPS and enough disk for library, SQLite WAL and backups. Check that host port
`4533` is free.

### 2. Prepare configuration

If `config.toml` is absent:

```bash
cp config.example.toml config.toml
openssl rand -base64 32   # use output as TokenEncryptionKey; never echo later
```

Set in `config.toml`:

| Key | Value |
|---|---|
| `BaseURL` | Public HTTPS origin, e.g. `https://music.example.com` |
| `TokenEncryptionKey` | Base64 of exactly 32 bytes; back it up |
| `SessionSecret` | Optional; empty generates `AppDataPath/session.key` |
| `DataFolder` | Local data root; Compose uses `/data` |
| `[Auth] Mode` | `builtin` for shared/production hosts |
| `[Auth] RPID` | Domain only, e.g. `music.example.com` |
| `[Auth] Origins` | Exact HTTPS origin(s), e.g. `["https://music.example.com"]` |
| `[Auth] AppleAppIDs` | Only if native Passkey/AASA is used; no placeholders in production |

For an existing music folder, first confirm the host path and relative container
directory name with the user. Then mount it under `/data` (for example
`<confirmed-host-music-path>:/data/<chosen-library-dir>`) and set
`DownloadDir = "<chosen-library-dir>"`. If a separate `DataDir` is requested,
choose it with the user and keep it outside the library directory.

### 3. Start the backend

Compose builds the fixed `mingyu-runtime:3.22` image from `deploy/Dockerfile`
with ffmpeg, curl and CJK fonts preinstalled, then mounts the core binary. No
Mingyu application image pull is needed; the first `--build` takes a moment,
after which container recreation is fast.

```bash
mkdir -p data
sudo chown -R 10001:10001 data
sudo chown 10001:10001 config.toml
sudo chmod 600 config.toml
chmod +x mingyu-server deploy/entrypoint.sh
docker compose up -d
docker compose ps
curl -fsS http://127.0.0.1:4533/healthz   # {"status":"ok"}
```

For a bare-metal install, ensure host `ffmpeg`/`ffprobe` are installed and run
`./mingyu-server -config /etc/mingyu/config.toml` under a service manager.

### 4. Optional: offline LRCLIB database (ask user first)

The LRCLIB SQLite dump is a large file. **Ask the user whether to download and
install it before doing anything.** If the user declines, skip this step and
continue with the configured lyric plugins.

If the user confirms, download the dump from <https://lrclib.net/db-dumps>,
decompress it, and place it at `AppDataPath/lrclib.sqlite3` (Compose default
`data/lrclib.sqlite3`, or `data/<External.DataDir>/lrclib.sqlite3`). Ensure it
is readable by uid `10001`:

```bash
test -s <confirmed-path>/lrclib.sqlite3
sudo chown 10001:10001 <confirmed-path>/lrclib.sqlite3
sudo chmod 0644 <confirmed-path>/lrclib.sqlite3
```

It is a separate read-only cache, not part of `mingyu.db`; never put it in the
library or commit it. If absent/unreadable, the server falls back to the configured lyric plugins.

### 5. Initialize first admin (fresh database only)

```bash
docker compose stop mingyu-server
docker compose run --rm --no-deps mingyu-server -auth-bootstrap <admin>
# capture printed recovery codes for the user; do not log them
docker compose start mingyu-server
```

The Compose entrypoint injects `-config /config/config.toml` automatically. Use
`-auth-reset <username>` the same way for existing users.

### 6. External reverse proxy and static frontend

Build the SPA (`cd web && npm ci && npm run build`) or extract
`mingyu-web.tar.gz`, and copy `web/dist/` to the static root of your reverse
proxy. The proxy must serve the SPA and proxy API paths to `127.0.0.1:4533`;
minimal Caddy host block:

```caddyfile
music.example.com {
    root * /data/wwwroot/music.example.com
    encode zstd gzip
    @api path /api/* /healthz /logout /.well-known/*
    handle @api {
        reverse_proxy 127.0.0.1:4533 {
            flush_interval -1
        }
    }
    handle {
        header Cache-Control "no-cache"
        try_files {path} /index.html
        file_server
    }
}
```

Use HTTPS; match `Auth.RPID`/`Auth.Origins` if Passkey is enabled; preserve
`flush_interval -1`; never rewrite unauthenticated `/api/*` responses into HTML
login redirects. When upgrading, update the backend runtime bundle files
(`mingyu-server`, `docker-compose.yml`, `deploy/entrypoint.sh`, `deploy/Dockerfile`) and the static
`web/dist/` directory.

### 7. Verify

```bash
docker compose ps
curl -fsS http://127.0.0.1:4533/healthz
curl -fsS http://127.0.0.1:4533/api/docs/ -o /dev/null -w '%{http_code}\n'
curl -fsS https://music.example.com/healthz
curl -fsS https://music.example.com/api/v1/server/info | head -c 300; echo
curl -fsS https://music.example.com/ | head -c 120; echo
```

Acceptance:

- container running/healthy; `/healthz` returns `{"status":"ok"}` on loopback
  and public HTTPS;
- public `/` returns the SPA `index.html` (served by the external static host);
- `/api/v1/server/info` returns JSON (not an HTML redirect);
- `/api/v1/server/info.version` matches the release tag (`v1.0.0` → `1.0.0`);
  cached GitHub Releases metadata appears in `update` when available;
- built-in login works for the configured origin;
- scan reaches `ffprobe`; `AppDataPath/mingyu.db` is local and owned by `10001`.

## Backup, upgrade, rollback

- Back up before upgrades: `mingyu.db` + `-wal`/`-shm` while stopped (or
  `./mingyu-server -config <config> -backup <dir>`), plus `config.toml`,
  `TokenEncryptionKey`, `SessionSecret`/`session.key`, cookies and covers.
- Upgrade: download the new release bundle, verify `SHA256SUMS`, replace
  `./mingyu-server`, `docker-compose.yml`, `deploy/entrypoint.sh` and `deploy/Dockerfile`, and run
  `docker compose up -d --build --force-recreate`; extract the new `mingyu-web.tar.gz`
  into the static root (or rebuild/sync `web/dist/`), then re-verify health and
  login.
- Rollback: stop the container/service and restore the previous binary and
  matching database snapshot/config. `-restore` refuses to overwrite an existing
  database.

## Failure playbook

| Failure | Action |
|---|---|
| Start fails | Check `docker compose logs mingyu-server`, TOML syntax, binary architecture and permissions |
| `/healthz` fails | Check container/service status, backend `Port` (4533) and logs |
| `apk add` fails at startup | Confirm the container has outbound HTTPS access to Alpine repositories |
| 401/403 after login | Check `Auth.RPID`, `Auth.Origins` (if Passkey), HTTPS and proxy paths |
| SPA routes 404 | Ensure external Caddy serves `web/dist` with SPA fallback and proxies `/api/*` to `127.0.0.1:4533` |
| Scan fails | Verify `ffprobe` in runtime and library permissions |
| Downloads/lyrics fail | Check the configured `mingyu-plugin` services and their health |
| SQLite locked/corrupt | Ensure one process and local disk; restore last valid database set + WAL/SHM |
| Upgrade broke behavior | Stop service; restore previous binary and matching database/config |

Report back: public URL, binary version/checksum, data/library paths, auth mode,
verification result, backup location (no secrets), and unresolved warnings.
