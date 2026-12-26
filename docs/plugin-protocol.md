# Plugin Protocol v1

The core is a neutral media server that talks to plugins only through HTTP and
JSON. Plugins implement source, lyrics and metadata integrations (search,
resolution, lyrics, metadata); the core owns library management, playback, caching, rate limits,
cooldowns, proxies, download persistence and scheduling. The core does not care
what language a plugin uses or how it gets its data.

AI is not part of the plugin protocol: it is a built-in core capability that
deployers configure with an OpenAI-compatible endpoint.

## 1. Capabilities

Capabilities are declared in the manifest's `capabilities` array. The core
routes by capability, never by plugin name.

### 1.1 Sources `source.*`

| Capability | Endpoint | Required | Description |
|---|---|---|---|
| `source.search` | `GET /v1/source/search` | for searchable sources | keyword search |
| `source.meta` | `GET /v1/source/meta` | optional | metadata by id |
| `source.resolve` | `GET /v1/source/resolve` | for playable sources | playable URL, headers, expiry |
| `source.stream` | `GET /v1/source/stream` | optional | audio bytes fallback, must support Range |
| `source.lyrics` | `GET /v1/source/lyrics` | optional | lyrics shipped with the source |
| `source.thumbnail` | `GET /v1/source/thumbnail` | optional | cover image bytes |
| `source.stored` | `POST /v1/source/stored` | optional | notify that a downloaded track is now stored in the library |

A plugin without `source.search` is a link-only source: the core only calls it
for pasted URLs or explicit `prefix:id` references.

### 1.2 Lyrics `lyrics.*`

| Capability | Endpoint | Required | Description |
|---|---|---|---|
| `lyrics.search` | `GET /v1/lyrics/search` | for lyrics plugins | return candidate lyrics |
| `lyrics.generate` | `POST /v1/lyrics/generate` | optional | generate lyrics from uploaded audio |

### 1.3 Metadata `metadata.search`

| Capability | Endpoint | Description |
|---|---|---|
| `metadata.search` | `GET /v1/metadata/search` | metadata and cover lookup for library enrichment |

## 2. General Conventions

- **Transport**: HTTP/1.1 or HTTP/2, UTF-8 JSON. The `/v1` path prefix is the
  protocol version.
- **Address**: the admin enters the plugin base URL (scheme, host, port and an
  optional path prefix; do not include `/v1`). The core appends `/v1/...` paths,
  so `https://example.com/mingyu` calls `https://example.com/mingyu/v1/manifest`.
- **Authentication**: each plugin has a `base_url` and optional `token`; every
  `/v1/*` request carries `Authorization: Bearer <token>`. Readiness probes may
  call `/v1/health` without a token.
- **IDs**: an `id` is an opaque string. The core stores `prefix:id`; query
  parameters are URL-encoded, so ids may be URLs or arbitrary strings.
- **Error responses**: non-2xx responses use:

```json
{"error": {"code": "rate_limited", "message": "try again later", "retry_after": 90}}
```

| code | Suggested HTTP | Meaning |
|---|---|---|
| `invalid_request` | 400 | invalid parameters |
| `auth_required` | 401 / 403 | authorization required or invalid token |
| `not_found` | 404 | resource not found |
| `rate_limited` | 429 | rate limited; optional `retry_after` seconds |
| `unavailable` | 503 | source temporarily unavailable |
| `unsupported` | 501 | operation not supported |
| `internal` | 500 | other error |

- **Timeouts and cancellation**: the core applies per-capability timeouts
  (search/resolve ~15s, meta/lyrics ~15s, metadata ~10s, generate up to 10min).
  Plugins must honor request cancellation.
- **Caching, rate limits, cooldowns, proxies, downloads**: owned by the core;
  plugins do not need to implement them.
- **Field compatibility**: clients ignore unknown fields; adding fields is not
  a breaking change.

## 3. Discovery and Lifecycle

### 3.1 Manifest

```http
GET /v1/manifest
```

```json
{
  "api_version": 1,
  "id": "example",
  "label": "Example",
  "prefix": "ex",
  "aliases": ["exa"],
  "url_patterns": ["example.com", "*.example.net", "*"],
  "capabilities": [
    "source.search",
    "source.meta",
    "source.resolve",
    "source.stream",
    "source.lyrics",
    "source.stored",
    "lyrics.search"
  ],
  "settings_url": "/ui"
}
```

- `api_version` must be `1`.
- `id`, `prefix` and every alias must be globally unique in the core; `prefix`
  is lowercase alphanumeric.
- `url_patterns` (optional) declares URLs supported by the plugin:
  - Host patterns (`example.com`, `*.example.net`) match the host and its
    subdomains.
  - `"*"` is a generic fallback and has lower priority than any specific host
    pattern.
  - When multiple plugins match, the more specific host pattern wins; ties
    follow the configured source order (default source first, then definition
    order).
  - A matched URL is passed as the original URL in `id` to
    `GET /v1/source/meta?id=<url-encoded URL>`. The plugin returns a normalized
    `Track` whose `id` may be a canonical id or the URL; later
    resolve/stream/download calls use the returned `id`.
  - Plugins declaring `url_patterns` must implement `source.meta`; plugins
    without `url_patterns` never receive URL routing.
- The core fetches and caches the manifest when adding a plugin and at startup.
  Unknown capability names are ignored.

### 3.2 Health Check (Required)

Every plugin must implement `GET /v1/health`; there is no custom health URL:

```http
GET /v1/health
```

```json
{"ok": true, "version": "1.2.0"}
```

If the check fails, returns `ok=false` or a non-200 status, the core marks the
plugin unavailable and does not register its capabilities.

### 3.3 Plugin Settings Page

- `settings_url` is optional and relative to the plugin `base_url`.
- The core reverse-proxies it under `/plugins/<id>/...` after admin
  authentication, injecting `Authorization: Bearer <token>`.
- The settings page uses relative paths for its own APIs, has no access to the
  core session cookie, and stores its own configuration.

## 4. Data Structures

### Track

```json
{
  "id": "track-123",
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "duration": 226,
  "cover_url": "https://...",
  "page_url": "https://...",
  "description": ""
}
```

- `id` and `title` are required; `duration` is in seconds; other fields may be
  omitted.
- Results without a positive duration are filtered by the core.

### LyricsResult

```json
{
  "id": "123",
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "duration": 226,
  "synced": true,
  "format": "lrc",
  "content": "[00:01.00]..."
}
```

- `format` is `lrc` or `text`; `synced` indicates timestamps are present.
- Matching, deduplication, cooldowns and persistence are handled by the core.

### MetadataResult

```json
{
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "year": 2005,
  "cover_url": "https://..."
}
```

## 5. Endpoints

### 5.1 source.search

```http
GET /v1/source/search?q=keywords&limit=10
```

```json
{"tracks": [Track, ...]}
```

### 5.2 source.meta

```http
GET /v1/source/meta?id=track-123
```

Returns one `Track`. When routed by `url_patterns`, `id` may be the raw URL.

### 5.3 source.resolve

```http
GET /v1/source/resolve?id=track-123
```

```json
{
  "url": "https://cdn.example/audio.m4a",
  "headers": {"X-Audio-Token": "..."},
  "expires_at": "2026-12-26T12:00:00Z"
}
```

`headers` and `expires_at` are optional; missing expiry uses the default TTL.

### 5.4 source.stream

```http
GET /v1/source/stream?id=track-123
Range: bytes=0-1048575
```

Returns audio bytes, must support Range (`200` / `206` / `416`) with
`Content-Type`, `Content-Length` and `Accept-Ranges`.

### 5.5 source.lyrics

```http
GET /v1/source/lyrics?id=track-123
```

```json
{"content": "[00:01.00]...", "format": "lrc", "synced": true}
```

### 5.6 source.thumbnail

```http
GET /v1/source/thumbnail?id=track-123
```

Returns image bytes (`image/jpeg`, `image/png` or `image/webp`).

### 5.7 source.stored

Optional notification sent by the core after a downloaded track has been written
to the library and indexed:

```http
POST /v1/source/stored
Content-Type: application/json
Authorization: Bearer <token>

{"id":"track-123"}
```

The core calls this endpoint only when the plugin manifest declares
`source.stored` and a newly downloaded track from that source is successfully
stored in the library. The plugin may release temporary files, caches or state
associated with `id`. Delivery is best-effort: non-2xx responses, timeouts or
network errors are logged and never roll back or fail the stored track. Failed
notifications stay pending in memory and are retried once on the next request
to the same plugin; after a successful delivery the core does not notify again.
Pending retries are not persisted across core restarts. Notifications are not
sent for tracks that were already in the library before the download.

### 5.8 lyrics.search

```http
GET /v1/lyrics/search?title=Song&artist=Artist&album=Album&duration=226&limit=6
```

```json
{"results": [LyricsResult, ...]}
```

### 5.9 lyrics.generate

```http
POST /v1/lyrics/generate
Content-Type: multipart/form-data

audio=<file>
title=<string>
artist=<string>
reference=<optional reference lyrics>
```

```json
{"content": "[00:01.00]...", "format": "lrc", "synced": true}
```

Synchronous in v1 with a long timeout; an async job path can be added later
without breaking compatibility.

### 5.10 metadata.search

```http
GET /v1/metadata/search?title=Song&artist=Artist&album=Album&duration=226&limit=5
```

```json
{"results": [MetadataResult, ...]}
```

## 6. Core Behavior

- `capabilities` drives routing and admin display; the core still handles
  `unsupported` / `not_found` at runtime and degrades gracefully.
- Plugin errors, rate limits and offline states are mapped to hints and
  cooldowns, never a 500 response.
- Multi-backend fallback is a core concern; plugins do not know about each
  other.
- Playback prefers the URL returned by `source.resolve`; `source.stream` is used
  only when the resolved URL is not directly playable.
- After a downloaded track is stored in the library, the core sends an optional
  `source.stored` notification when the plugin declares that capability.
