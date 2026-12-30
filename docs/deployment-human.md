# Human deployment guide

Mingyu Server uses a **split frontend/backend deployment**:

- **Backend**: one static Go binary shipped in the per-architecture release bundle
  `mingyu-server-linux-<arch>.tar.gz` (containing `mingyu-server`, `docker-compose.yml`,
  `deploy/entrypoint.sh`, `deploy/Dockerfile`, `config.example.toml`, `LICENSE`). No prebuilt Mingyu
  Docker image is published; the Compose file builds the fixed `mingyu-runtime:3.22`
  runtime image from `deploy/Dockerfile` with ffmpeg and CJK fonts preinstalled, then mounts the binary.
  It provides the HTTP API on port `4533`.
- **Frontend**: static files built from `web/` (`npm run build` → `web/dist/`),
  or the separate `mingyu-web.tar.gz` release asset. Serve them with
  Caddy/nginx/your static host, and reverse-proxy `/api/*`, `/healthz`,
  `/logout` and `/.well-known/*` to the backend.
- **Plugins**: first-party `mingyu-plugin` services provide your own audio sources,
  lyrics and metadata, configured in Admin → System → Plugins. Every plugin must serve
  `/v1/manifest`, `/v1/health` and its capability endpoints.

The backend runtime bundle and frontend assets are separate artifacts; the
Compose file only runs the backend. Releases also publish `SHA256SUMS`, and the
release tag (for example `v1.0.0`) must match `ServerVersion` in the binary.

For an automated checklist see [deployment-agent.md](deployment-agent.md).

## Requirements

- Linux host (binary: `linux/amd64` or `linux/arm64`) with a persistent **local**
  disk for data (do not put SQLite on SMB/NFS).
- `ffmpeg` and `ffprobe` available to the backend. The supplied Compose file
  installs them inside the container; for bare-metal runs install them on the
  host.
- Optional: Docker + Compose for the container deployment path.
- A domain and HTTPS reverse proxy/static host (Caddy/nginx) serving `web/dist/`
  and forwarding API paths to `127.0.0.1:4533`.
- Outbound HTTPS access from plugin services for audio sources, metadata and
  lyrics.
- Passkey/TOTP login requires HTTPS; Passkey additionally needs matching
  `Auth.RPID` / `Auth.Origins` (optional config fields).

## Deploy the backend

Download from GitHub Releases or build locally. Release assets:

- `mingyu-server-linux-amd64.tar.gz` / `mingyu-server-linux-arm64.tar.gz`: backend
  runtime bundle containing `mingyu-server`, `docker-compose.yml`,
  `deploy/entrypoint.sh`, `config.example.toml` and `LICENSE`
- `mingyu-web.tar.gz`: frontend static assets (`web/dist/` contents)
- `SHA256SUMS`: SHA-256 checksums for the archives above

```bash
VERSION=v1.0.0
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-server-linux-amd64.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-web.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/SHA256SUMS"
sha256sum -c SHA256SUMS
mkdir -p mingyu-server && tar -xzf mingyu-server-linux-amd64.tar.gz -C mingyu-server
cd mingyu-server
cp config.example.toml config.toml
```

`config.example.toml` is fully commented: an empty `config.toml` uses defaults.
Optionally uncomment `BaseURL`, `Auth.RPID`/`Auth.Origins`, etc. The bundle
already contains every file needed by Compose; no extra downloads of
`docker-compose.yml` or the entrypoint script are required.

Equivalent deployment directory when building from a source checkout:

```bash
cp config.example.toml config.toml
make server-linux
chmod +x mingyu-server deploy/entrypoint.sh
```

Defaults with an empty `config.toml`:

- `DataFolder = "/data"` (mount `./data:/data`)
- `Address = "0.0.0.0"`, `Port = 4533`
- `Auth.Mode = "builtin"`; `session.key` and `token.key` are auto-generated under
  `AppDataPath` on first start
- `External.DownloadDir = "Online"`, `External.DataDir = ""` (app data lives
  directly under `/data` unless you set `DataDir`)

Prepare permissions (the Compose entrypoint runs the server as uid/gid
`10001`) and start:

```bash
mkdir -p data
sudo chown -R 10001:10001 data
sudo chown 10001:10001 config.toml && sudo chmod 600 config.toml
docker compose up -d
curl -fsS http://127.0.0.1:4533/healthz   # {"status":"ok"}
curl -fsS http://127.0.0.1:4533/api/v1/server/info   # inspect version / update
```

`docker-compose.yml` builds the fixed `mingyu-runtime:3.22` image from
`deploy/Dockerfile` with `ffmpeg`, `curl`, `su-exec` and CJK fonts preinstalled,
so no pull of a prebuilt Mingyu image is required and container recreation is
fast. The container mounts `./mingyu-server`, `./data` and `./config.toml`; on
upgrade replace the binary, Compose file, Dockerfile and entrypoint from the
new release bundle, rebuild the runtime image if the Dockerfile changed, and
rerun `docker compose up -d --force-recreate`.

For a bare-metal install, run the binary directly:

```bash
./mingyu-server -config /etc/mingyu/config.toml
```

## Serve the frontend

Extract the frontend release archive or build from source:

```bash
# use mingyu-web.tar.gz from the release (contains web/dist/ contents)
tar -xzf mingyu-web.tar.gz -C /data/wwwroot/music.example.com

# or build from source and copy to your static root
cd web
npm install
npm run build
# copy web/dist/ to e.g. /srv/mingyu or /data/wwwroot/music.example.com
```

Example host Caddy block serving the SPA and proxying the API:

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

    @assets path /assets/*
    handle @assets {
        header Cache-Control "public, max-age=31536000, immutable"
        file_server
    }

    handle {
        header Cache-Control "no-cache"
        try_files {path} /index.html
        file_server
    }
}
```

`Auth.RPID` and `Auth.Origins` must match the public HTTPS domain if you enable
Passkey login. `BaseURL` is optional; when empty, absolute URLs are derived from
the request.

Important: when updating, update **both** the backend binary and the static
frontend directory (`web/dist/`), otherwise the public page keeps using the old
frontend.

## First administrator

On a fresh database, stop the container and run the offline bootstrap:

```bash
docker compose stop mingyu-server
docker compose run --rm --no-deps mingyu-server -auth-bootstrap admin
docker compose start mingyu-server
```

The Compose entrypoint injects `-config /config/config.toml`; pass only the
extra server flags after the service name. Save the printed recovery codes
privately. Use `-auth-reset <username>` the same way to re-issue recovery codes
and revoke sessions for an existing user.

## Existing music folder and data layout

Mount your music directory under `/data` and point `External.DownloadDir` at the
relative directory name you chose:

```yaml
volumes:
  - ./data:/data
  - ./config.toml:/config/config.toml:ro
  - /path/to/your/music:/data/music
```

```toml
[External]
DownloadDir = "music"
DataDir = ""    # optional separate app-data subdir; keep it outside the library
```

Everything under `/data` must be writable by uid `10001`.

## Plugins

Audio sources, lyrics and metadata are integrated through the first-party
`mingyu-plugin` services. Deploy them and add each one in
Admin → System → Plugins with:

- plugin base URL (`http://host:port` or `https://example.com/mingyu`; no `/v1` suffix)
- optional bearer token

The core always calls `/v1/manifest`, `/v1/health` (mandatory) and the
capability endpoints under `/v1/...`. There is no custom health-check URL field.

Optional local lyrics database: download the LRCLIB dump yourself and place it
at `AppDataPath/lrclib.sqlite3` (for example `./data/lrclib.sqlite3` when
`External.DataDir` is empty). The server only reads that user-provided file; it
is read-only and provided by the deployer.

## Backups and upgrades

- Back up `config.toml`, `data/` (`mingyu.db`, `session.key`, `token.key`) and
  the library. The server snapshots SQLite daily at 02:00 into
  `AppDataPath/backups` (`BackupKeep` defaults to 3).
- Manual snapshots while stopped: `./mingyu-server -config config.toml -backup
  /safe/dir` and `-restore`.
- Upgrade: back up, download the new release bundle and verify `SHA256SUMS`,
  replace `./mingyu-server`, `docker-compose.yml` and `deploy/entrypoint.sh`,
  `docker compose up -d --force-recreate`, then extract the new `mingyu-web.tar.gz`
  or rebuild/sync `web/dist/` on the static host.
- Version check: `GET /api/v1/server/info` returns `version` plus cached GitHub
  Releases metadata in `update` (`latestVersion`, `updateAvailable`, `releaseUrl`,
  `releaseNotes`, `publishedAt`); `update` is omitted when the check fails.

## Manual / systemd (optional)

Docker is optional. For a bare-metal install, build with `make build`, install
`ffmpeg` on the host, run `./mingyu-server -config /etc/mingyu/config.toml`
with `DataFolder` set as needed, serve `web/dist` with Caddy/nginx and proxy API
paths to `127.0.0.1:4533`.
[deploy/mingyu-server.service](../deploy/mingyu-server.service) is a systemd
example.
