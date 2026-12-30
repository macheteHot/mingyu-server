# Mingyu Server

[English](README.md) · [简体中文](README.zh-CN.md)

Mingyu Server is a plugin-first, self-hosted music server: the local library is the core asset, and plugins are first-class citizens. Audio sources, lyrics, metadata and artist portraits are provided by independent plugin services through one unified protocol. The core owns the library, playback, caching, transcoding, accounts and APIs that power Mingyu clients and the built-in Web app.

**Mingyu client / feedback:** <https://github.com/macheteHot/mingyu-client>

## Features

- **Local library**: incremental scans, automatic organization, cover and lyric sidecars, metadata editing, locking
- **Playback**: direct local streaming, shared ffmpeg transcode cache, and a core-managed temporary playback cache for source tracks (probe, faststart remux/transcode when needed), HTTP Range/ETag, signed media URLs, queue and history
- **Plugins are first-class citizens**: audio sources, lyrics, metadata and artist portraits are independently deployed plugin services using one protocol, configured and managed in the admin UI
- **Downloads**: source tracks added to favorites or playlists (or downloaded explicitly by an admin) are persisted into the library and indexed like local files; ordinary playback only uses the temporary core playback cache and is not added to the library
- **Lyrics**: plugin providers plus an optional user-provided local database, matching, bilingual translation, word-level timing and high-precision generation
- **AI helper**: OpenAI-compatible metadata cleanup, search ranking, private FM recommendations and lyric translation (configured in the admin UI)
- **Accounts and APIs**: Passkey, TOTP, recovery codes, invite registration, client tokens and the `/api/v1` JSON API
- **Web app**: React 19 + TypeScript + Vite + Ant Design, Chinese and English UI
- **Storage**: SQLite (`AppDataPath/mingyu.db`) in WAL mode; no CGO

## Plugins are first-class citizens

Mingyu Server is plugin-first by architecture: plugins are not bolt-on extensions or patches, but a core part of the system.

- **The core owns the fundamentals**: library indexing, playback and caching, transcoding, accounts, search orchestration, downloads and APIs stay in the Go core
- **Plugins own external capabilities**: audio sources and streaming, lyrics, metadata lookup and artist portraits are delivered by independently deployed services over one HTTP plugin protocol
- **Equal treatment across every flow**: plugin tracks use stable `so-p-…` IDs and move through search, playback, favorites, playlists, downloads, radio/FM, processing status and library indexing alongside local tracks
- **Managed by the core**: plugins declare capabilities in `/v1/manifest`; the core provides health checks, URL matching rules, reverse-proxied settings pages and per-plugin configuration, and a failing plugin never prevents the core from starting
- **Extensible without core changes**: capabilities such as `source.search`, `source.stream`, `source.resolve`, `lyrics.search`, `metadata.search` and `artist.avatar` are declared through the plugin protocol, so new plugins require no server or client changes

## ID conventions (client contract)

Entity IDs are stable, opaque, URL-safe strings. Clients may rely on the fixed prefixes below, but must treat the remainder as opaque: do not parse, construct, alter case or infer metadata from it, and always URL-encode IDs in URL paths and query parameters.

| Entity | Prefix | Current format | Notes |
|---|---|---|---|
| Locally scanned song | `so-` | `so-` + 16 lowercase hex | Stable library ID |
| Plugin temporary song | `so-p-` | `so-p-` + 32 lowercase hex | Stable across preview, download and indexing; the downloaded library track keeps the same ID |
| Artist | `ar-` | `ar-` + 16 lowercase hex | |
| Album | `al-` | `al-` + 16 lowercase hex | `coverArt` may append `~<hash>` |
| Playlist | — | 32 lowercase hex | Playlist cover IDs use `pl-<playlistId>` |

Client requirements:

- Every song ID starts with `so-`; a `so-p-` ID means the song originated as a plugin temporary song.
- A `so-p-…` song can become a local library song without changing its ID. Clients must update the same queue/item/playlist entry in place instead of treating it as a new song, and use `temporary`, `downloadState`, `metadataPending` and `GET /api/v1/songs/{id}/processing` to follow the transition.
- Legacy `<source-prefix>:<remote-id>` references remain accepted by several endpoints for compatibility with older clients, but new clients should use the stable `so-…` song ID returned by the API.
- The fixed prefixes above are part of the client contract; any future ID format change will keep these prefixes or introduce a new explicit prefix.

## Architecture

```
                 HTTPS
  Browser  ──►  Caddy/nginx (static SPA from web/dist/)
                   │
                   │ /api/*, /healthz, /logout, /.well-known/*
                   ▼
            mingyu-server (Go HTTP API, default port 4533)
                   │
                   │ HTTP plugin protocol
                   ▼
            mingyu-plugin services (sources / lyrics / metadata)
```

- **Backend**: one static Go binary. The supplied Compose file builds the fixed `mingyu-runtime:3.22` image from `deploy/Dockerfile` (with ffmpeg and CJK fonts preinstalled) and runs the mounted binary. It serves the JSON API only.
- **Frontend**: static files built from `web/` and hosted by Caddy/nginx together with the API reverse proxy.
- **Plugins**: independent services implementing the [plugin protocol](docs/plugin-protocol.md), providing audio sources, lyrics, metadata and artist portraits as first-class parts of the server.

## Quick start

### 1. Build and run the backend

```bash
cp config.example.toml config.dev.toml
# Optional: config.dev.toml can stay empty; set DataFolder = "./data" for local runs.
go run . -config config.dev.toml   # API: http://127.0.0.1:4533/api/docs/
```

Or run the backend container with the GitHub Release runtime bundle and Compose file. Releases do not publish a prebuilt Mingyu Docker image; assets are:

- `mingyu-server-linux-amd64.tar.gz` / `mingyu-server-linux-arm64.tar.gz`: contains `mingyu-server`, `docker-compose.yml`, `deploy/entrypoint.sh`, `deploy/Dockerfile`, `config.example.toml`, `LICENSE`
- `mingyu-web.tar.gz`: frontend static assets (`web/dist/` contents)
- `SHA256SUMS`: archive checksums

```bash
VERSION=v1.0.0
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-server-linux-amd64.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/SHA256SUMS"
sha256sum -c SHA256SUMS
mkdir -p mingyu-server && tar -xzf mingyu-server-linux-amd64.tar.gz -C mingyu-server
cd mingyu-server
cp config.example.toml config.toml
mkdir -p data && sudo chown -R 10001:10001 data
sudo chown 10001:10001 config.toml && sudo chmod 600 config.toml
docker compose up -d --build
```

When building from a source checkout, run `cp config.example.toml config.toml && make server-linux && docker compose up -d --build`.

`docker-compose.yml` builds the fixed `mingyu-runtime:3.22` image from `deploy/Dockerfile` (Alpine with ffmpeg, curl, su-exec and CJK fonts preinstalled), mounts `./mingyu-server`, `./data:/data` and `./config.toml:/config/config.toml`, and publishes the backend on `127.0.0.1:4533`. An empty `config.toml` works: `DataFolder=/data`, `Auth.Mode=builtin`, and `session.key` / `token.key` are generated under `/data` on first start. The frontend is not part of the container; extract `mingyu-web.tar.gz` and serve `web/dist/` separately. `GET /api/v1/server/info` returns the server `version` plus cached GitHub Releases update metadata in `update`.

### 2. Build and serve the frontend

```bash
cd web
npm install
npm run build
# serve web/dist/ from your static host
```

For local development:

```bash
cd web
npm run dev   # Web: http://127.0.0.1:5173/
```

Configure your reverse proxy to serve `web/dist/` and proxy `/api/*`, `/healthz`, `/logout` and `/.well-known/*` to `127.0.0.1:4533`. See the [human deployment guide](docs/deployment-human.md) for a complete Caddy example.

### 3. Install plugins

Audio sources, lyrics, metadata and artist portraits are integrated through independent plugin services. Deploy the plugin services and add them in **Admin → System → Plugins** with:

- base URL (`http://host:port`, or with a path prefix such as `https://example.com/mingyu`; do not include `/v1`)
- optional bearer token

Every plugin must expose `GET /v1/manifest` and `GET /v1/health` (mandatory). Plugin base URLs and capability rules are defined in [docs/plugin-protocol.md](docs/plugin-protocol.md); see the plugin development guides below for implementation details.

## Configuration

`config.example.toml` is a fully commented reference of supported fields. An empty `config.toml` is valid and uses the defaults; uncomment only fields you need:

- server address/port and `DataFolder` (`/data` by default for containers)
- optional `Auth.RPID` / `Auth.Origins` for Passkey login
- library layout (`External.DownloadDir`, `External.DataDir`), download concurrency and disk floor
- API switches and media URL/cache TTLs

Secrets are optional: when `SessionSecret` / `TokenEncryptionKey` are omitted they are generated once into `AppDataPath/session.key` and `AppDataPath/token.key`.

## Optional: local LRCLIB dump database

Lyrics come from lyric plugins. An administrator can also download the public LRCLIB SQLite dump from <https://lrclib.net/db-dumps>, decompress it and place it at `AppDataPath/lrclib.sqlite3`. The server only reads this user-provided local file (read-only); it does not bundle, mirror or auto-download the data. When present, the local matcher is queried before lyric plugins; when missing, plugins handle lookups normally. Check LRCLIB's terms and local copyright rules before using the dump.

`AppDataPath` is derived from `DataFolder` and `External.DataDir`: when `External.DataDir` is non-empty it is `DataFolder/External.DataDir`, otherwise it is `DataFolder` itself. For example, with the Compose default mount `./data:/data` and `DataFolder=/data`, an unset `External.DataDir` means the host file goes at `./data/lrclib.sqlite3`; with `External.DataDir = "system"` it goes at `./data/system/lrclib.sqlite3`. That directory must be mounted into the container and the file must be readable by the container process (it runs as uid `10001`). The file is checked only at startup, so restart the container after placing it.

## Documentation

| Document | Contents |
|---|---|
| [docs/plugin-protocol.md](docs/plugin-protocol.md) | Plugin protocol v1 (API contract) |
| [docs/plugin-development.md](docs/plugin-development.md) | Plugin development guide |
| [docs/deployment-human.md](docs/deployment-human.md) | Human deployment guide |
| [docs/deployment-agent.md](docs/deployment-agent.md) | Agent deployment runbook |
| [docs/features.md](docs/features.md) | Features and user-facing behavior |
| [docs/clients.md](docs/clients.md) | Client and media API notes |
| [docs/api-v1.md](docs/api-v1.md) | `/api/v1` API contract |
| [docs/openapi.yaml](docs/openapi.yaml) | OpenAPI 3.1 specification |

## Content and sources

The core provides library management, playback, accounts and the plugin
integration layer. Audio sources, media content, lyrics and metadata are
provided by separately deployed plugins. Operators and users are responsible for
ensuring that any configured plugin, source, downloaded media, lyrics or
metadata complies with applicable copyright laws, licenses and the terms of the
service they use.

## License

Released under the [MIT License](LICENSE). Third-party components keep their own licenses.
