# Plugin Protocol v1

The core is a neutral media server that talks to plugins only through HTTP and
JSON. Plugins implement source, lyrics and metadata integrations (search,
streaming, lyrics, metadata); the core owns library management, playback, caching, rate limits,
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
| `source.resolve` | `GET /v1/source/resolve` | optional (recommended for URL routing) | map an external URL to a stable canonical id without fetching metadata |
| `source.stream` | `GET /v1/source/stream` | for playable sources | returns full original audio bytes |
| `source.lyrics` | `GET /v1/source/lyrics` | optional | Return authoritative lyrics for the recording identified by this source’s canonical `id`. The text must match that recording. With `synced: true`, timestamps must align with the playback timeline of the audio served for that ID. The core treats normalized content as an exact match and may cache it without matching again. Return `404 not_found` if uncertain; never guess. |
| `source.thumbnail` | `GET /v1/source/thumbnail` | optional | cover image bytes |

A plugin without `source.search` is a link-only source: the core only calls it
for pasted URLs or explicit `prefix:id` references.

### 1.2 Lyrics `lyrics.*`

| Capability | Endpoint | Required | Description |
|---|---|---|---|
| `lyrics.search` | `GET /v1/lyrics/search` | for lyrics plugins | Search by title across sources and return candidates in relevance order. Artist and album refine the query; `duration` is a hint in seconds. Use this role for external catalogs and fuzzy matching. The core handles matching, deduplication, cooldowns and persistence. |
| `lyrics.generate` | `POST /v1/lyrics/generate` | optional | generate lyrics from uploaded audio |

### 1.3 Metadata `metadata.search`

| Capability | Endpoint | Description |
|---|---|---|
| `metadata.search` | `GET /v1/metadata/search` | metadata and cover lookup for library enrichment |

### 1.4 Artist avatar `artist.avatar`

| Capability | Endpoint | Required | Description |
|---|---|---|---|
| `artist.avatar` | `GET /v1/artist/avatar` | optional | artist portrait image bytes by name |

## 2. General Conventions

- **Transport**: HTTP/1.1 or HTTP/2, UTF-8 JSON. The `/v1` path prefix is the
  protocol version.
- **Address**: the admin enters the plugin base URL (scheme, host, port and an
  optional path prefix; do not include `/v1`). The core appends `/v1/...` paths,
  so `https://example.com/mingyu` calls `https://example.com/mingyu/v1/manifest`.
- **Authentication**: each plugin has a `base_url` and optional `token`; every
  `/v1/*` request carries `Authorization: Bearer <token>`. Readiness probes may
  call `/v1/health` without a token.
- **IDs**: split `prefix:id` at the first colon. The opaque track ID may contain
  colons or a URL. URL-encode query values. After trimming, the core accepts
  1–4096 UTF-8 bytes excluding ASCII controls and DEL. Manifest `id` must be
  nonblank; `prefix` matches `[a-z0-9]+`. Alias conflicts are checked after
  trimming and lowercasing. No separate alias character rule or explicit length
  limit on manifest ID, prefix or alias is enforced.
- **Error responses**: non-2xx responses use:

```json
{"error": {"code": "rate_limited", "message": "try again later", "retry_after": 90}}
```

| code | Suggested HTTP | Meaning |
|---|---|---|
| `invalid_request` | 400 / 416 | invalid parameters / unsatisfiable byte range |
| `invalid_token` | 403 | missing or incorrect plugin Bearer token; check the connection settings |
| `auth_required` | 401 | upstream login or credentials required |
| `not_found` | 404 | resource not found |
| `not_initialized` | 428 | plugin configuration has not been injected via `/v1/init` |
| `rate_limited` | 429 | rate limited; optional `retry_after` seconds |
| `unavailable` | 503 | source temporarily unavailable |
| `unsupported` | 501 | operation not supported |
| `internal` | 500 | other error |

- **Compatibility**: explicit error codes take precedence. Without one the core
  maps 403 to `invalid_token` and 401 to `auth_required`.
- **Timeouts**: Runtime deadlines depend on the caller (e.g. source search/meta/lyrics 15s,
  resolve 10s, lyrics search client 20s). Full streams follow the core download
  deadline. Stop upstream work on cancellation or disconnect.
- **Storage**: The core owns library downloads, playback and transcode caches, and their cleanup.
  Do not duplicate these stores. Plugins may write logs, deployment files and runtime
  working files in their own directories. Redact credentials, cookies, injected
  values and signed URLs. Resolved URLs may be cached briefly in memory.
- **Field compatibility**: clients ignore unknown fields; adding fields is not
  a breaking change.

## 3. Discovery and Lifecycle

### 3.1 Manifest

The core fetches manifests at startup, on plugin reload and when adding or editing
a connection. After an upgrade, reload plugins or restart the core to discover new
capabilities. A manual health check uses the cached manifest. Health checks run
on discovery/configuration and on demand; there is no guaranteed polling interval.
HTTPS uses normal certificate and hostname verification. For a private CA, install
its root in the core runtime’s trust store. There is no per-plugin CA setting.

The plugin client does not automatically retry 503 or 429. Cooldowns depend on
the caller: lyrics search honors positive `retry_after` seconds (default 10 min).
For `428 not_initialized` with complete config, the client initializes and retries once.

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
    "lyrics.search"
  ],
  "settings_url": "/ui",
  "config_schema": [
    {"key": "cookie", "label": "Cookie", "type": "password", "required": true},
    {"key": "region", "label": "Region", "type": "select", "default": "cn",
     "options": [{"value": "cn", "label": "China"}, {"value": "overseas", "label": "Overseas"}]},
    {"key": "concurrency", "label": "Concurrency", "type": "number", "default": 2, "min": 1, "max": 8}
  ]
}
```

- `api_version` must be `1`.
- `id`, `prefix` and every alias must be globally unique in the core; `prefix`
  is lowercase alphanumeric.
- `config_schema` (optional) is a flat array of configuration fields. When
  present, the core renders the admin form, stores the values (encrypting
  `password` fields at rest) and injects them through `POST /v1/init`.
  Supported field properties: `key` (`[a-z0-9_]+`), `label`, `type` (`text`,
  `textarea`, `password`, `number`, `select`, `boolean`), `required`, `default`, `options`
  (`select` only, `[{value, label}]`), `min`/`max` (`number` only),
  `placeholder`, `help`. Nested objects, arrays, conditional fields and custom
  widgets are not supported. Complex plugins omit `config_schema` and configure
  themselves from deployment files/environment or `settings_url`.
- `url_patterns` (optional) declares URLs supported by the plugin:
  - Host patterns (`example.com`, `*.example.net`) match the host and its
    subdomains.
  - `"*"` is a generic fallback and has lower priority than any specific host
    pattern.
  - When multiple plugins match, the more specific host pattern wins; ties
    follow the configured source order (default source first, then definition
    order).
  - A matched URL is first normalized through `GET /v1/source/resolve?url=<url-encoded URL>`
    into the plugin's stable canonical id. That id must be accepted directly by
    `meta`, `stream`, `lyrics` and `thumbnail`, and URL variants (extra query
    parameters, short links, alternate hosts) must map to the same id. The core
    checks the local library with this id first and skips `source.meta` when the
    song is already present.
  - If `source.resolve` is absent or fails, the core keeps the legacy fallback:
    it passes the raw URL in `id` to `GET /v1/source/meta?id=<url-encoded URL>`;
    the plugin returns a normalized `Track` whose `id` is a stable canonical id,
    and later calls use that `id`. The core caches link metadata so repeated
    pastes do not call the plugin again.
  - Plugins declaring `url_patterns` must implement `source.meta`; plugins
    without `url_patterns` never receive URL routing.
- The core fetches and caches the manifest when adding a plugin and at startup.
  Unknown capability names are ignored.

### 3.2 Health Check (Required)

`HealthResult.message` is an optional diagnostic string shown on failures by the checker. Omit secrets.

Every plugin must implement `GET /v1/health`; there is no custom health URL:

```http
GET /v1/health
```

```json
{"ok": true, "version": "1.2.0"}
```

```json
{"ok": false, "reason": "uninitialized"}
```

- A non-200 status, network failure, or `ok=false` without `reason:
  "uninitialized"` marks the plugin unavailable and excludes its capabilities.
- `{"ok": false, "reason": "uninitialized"}` means the plugin is running but has
  no configuration in memory yet. If the core has a complete stored config it
  calls `/v1/init` and rechecks health; otherwise the admin UI shows a
  "needs configuration" reminder and does not call init.

### 3.3 Configuration Injection (`/v1/init`)

The core sends `EffectiveConfig`: declared keys only, normalized values and
defaults applied. Empty optional keys may be absent. Accept missing keys and
never persist injected config. If a subprocess requires a file, use a private
temporary directory (`0700`) and a `0600` file. Remove it after use, on config
replacement and at shutdown; clean up crash leftovers on startup. Never depend
on the file surviving a restart.

Example request for a plugin declaring `config_schema`:

```http
POST /v1/init
Authorization: Bearer <token>
Content-Type: application/json

{"config": {"cookie": "abc", "region": "cn", "concurrency": 2}}
```

```json
{"ok": true}
```

- The core calls `/v1/init` when a plugin is added or its config is saved, on
  startup/reload, and when a capability request returns 428 while a complete
  config is stored. `init` must be idempotent and atomically replace the
  in-memory configuration.
- Validation failures return `400` + `invalid_request` (optionally with
  `fields` mapping field keys to messages) and the core does not persist the
  new config.
- After a plugin process restart the memory config is gone; the plugin reports
  `uninitialized` from `/v1/health` and returns HTTP `428` with code
  `not_initialized` on capability endpoints until the core initializes it
  again. The core re-initializes and retries the failed request once. If stored
  required fields are incomplete, the core does not call init and shows the
  admin reminder instead.
- `password` fields are encrypted at rest by the core and are never returned
  in plaintext by admin APIs; submitting an empty value keeps the stored value.

Example validation failure (HTTP 400):

```json
{"error":{"code":"invalid_request","message":"Invalid configuration","fields":{"region":"Unsupported region","cookie":"Required"}}}
```

### 3.4 Plugin Settings Page

- `settings_url` is optional and relative to the plugin `base_url`. It remains
  supported for complex plugins without `config_schema`.
- The core reverse-proxies it under `/plugins/<id>/...` after admin
  authentication, injecting `Authorization: Bearer <token>`.
- The settings page uses relative paths for its own APIs, has no access to the
  core session cookie, and stores its own configuration.

## 4. Data Structures

[JSON Schema](schema/plugin-v1.schema.json) validates `Manifest` by default. Use `#/$defs/Track`, `#/$defs/ErrorEnvelope`, etc. for other payloads. Its enums list known v1 values; the core ignores unknown capabilities.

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
- For `source.lyrics`, `synced: true` guarantees timestamps aligned to the audio playback timeline for this canonical ID.

### MetadataResult

```json
{
  "id": "123456789",
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "album_artist": "Album Artist",
  "year": 2005,
  "track_number": 3,
  "disc_number": 1,
  "duration": 226,
  "genre": "Pop",
  "label": "Label",
  "isrc": "US-ABC-24-00001",
  "upc": "123456789012",
  "language": "en",
  "page_url": "https://...",
  "cover_url": "https://...",
  "lyrics": "..."
}
```

- `title` and `artist` are required; every other field is optional and a
  missing field never overwrites existing local information.
- `id` is the metadata provider's track id for reference only; the core always
  keeps its local song id.
- `duration` is in seconds. Search requests include the local track duration as
  a hint; returned duration is reference-only and never overwrites the local
  probed duration, codec, bitrate or other file information. Local song and
  audio file data remain authoritative.
- `year` is a four-digit year; `track_number` and `disc_number` are positive
  integers.
- `genre`, `label`, `isrc`, `upc`, `language`, `album_artist`, `page_url`,
  `cover_url` and optional plain-text `lyrics` are all optional; unknown fields
  are ignored by the core.

## 5. Endpoints

`song_id` is an optional opaque core library ID. Accept its absence and keep it
distinct from the source `id`. It is a query parameter on `source.lyrics`,
`lyrics.search` and `metadata.search`, and a multipart field on `lyrics.generate`.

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
For `source.lyrics`, `synced: true` guarantees timestamps aligned to the audio playback timeline for this canonical ID.

### 5.3 source.resolve

```http
GET /v1/source/resolve?url=https%3A%2F%2F...
```

```json
{"id": "track-123"}
```

Maps an external URL (including variants with extra query parameters,
mobile hosts or short links) to the plugin's stable canonical locator. This
endpoint should be lightweight and must not fetch title/cover metadata; if a
short link must be followed, apply a short timeout. The returned `id` must match
the canonical ID used by search/meta and must be directly accepted by
`source.meta`, `source.stream`, `source.lyrics` and `source.thumbnail`. Return
`400` + `invalid_request` or `404` + `not_found` when it cannot be resolved.

### 5.4 source.stream

```http
GET /v1/source/stream?id=track-123
```

Without `Range`, returns the complete original audio bytes as a streaming
`200` response body with a suitable `Content-Type` (for example `audio/mp4`,
`audio/mpeg`, `audio/webm`, `audio/flac` or `audio/ogg`).

**Support for `Range` / `Accept-Ranges` is strongly recommended** (the core
first probes with `Range: bytes=0-0`):

```http
GET /v1/source/stream?id=track-123
Range: bytes=0-0
```

```http
206 Partial Content
Accept-Ranges: bytes
Content-Range: bytes 0-0/1234567
Content-Length: 1
Content-Type: audio/mp4
```

Requirements:

- For a single satisfiable GET range (`bytes=start-end`, `bytes=start-` or
  `bytes=-count`), return `206`, `Accept-Ranges: bytes`, `Content-Range` and
  the actual `Content-Length`. Clamp the end to the last byte.
- Ignore malformed or multiple ranges and return the full `200` response.
  For HEAD ignore Range (RFC 9110 §14.2); send full GET headers and no body.
- For an unsatisfiable range (start beyond the last byte or `bytes=-0`), return
  `416`, `Content-Range: bytes */<total>` and the JSON `invalid_request` envelope.
- For suffix ranges with unknown length, first try upstream HEAD or a
  `bytes=0-0` probe. If length remains unknown, a full `200` is allowed.
- proxy upstream Range when available; if upstream ignores Range and returns
  `200`, slice it into `206` when the total length is known;
- if the upstream needs extra resolution to support Range, a short-lived,
  droppable in-memory cache of the resolved upstream URL is optional (not a
  protocol requirement): avoid repeating resolution or starting a full download
  for every probe/range request, and always be able to re-resolve when the
  cache is missing or expired; never persist it to disk or rely on it for
  correctness;
- a full GET without Range may still stream the proxy response or the original
  complete-stream implementation.

The core prefers using this stream directly as ffmpeg/ffprobe input or proxying
it to clients, which speeds up probing, transcoding, prewarming and playback.
Plugins without `Range` remain compatible, but the core falls back to
downloading the full stream into the temporary playback cache first, which
makes first playback significantly slower. Plugins still do not need to
implement faststart, transcoding, or client-facing `ETag`/`Seek` semantics;
`Content-Length` is optional for 200 responses. The core owns cancel/timeout
behavior and stops reading when the download is aborted.

### 5.5 source.lyrics

Return authoritative lyrics for the recording identified by this source’s canonical `id`. The text must match that recording. With `synced: true`, timestamps must align with the playback timeline of the audio served for that ID. The core treats normalized content as an exact match and may cache it without matching again. Return `404 not_found` if uncertain; never guess.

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

For thumbnail requests the core calls `source.thumbnail` when declared. Failure
does not trigger a `cover_url` retry on that plugin. Without this capability the
core can fetch `Track.cover_url` from cached metadata or `source.meta`.
Library downloads try `cover_url` first, then request a thumbnail if still missing
artwork. Ordinary online track results omit the raw URL; never embed secrets in it.

### 5.7 lyrics.search

Search by title across sources and return candidates in relevance order. Artist and album refine the query; `duration` is a hint in seconds. Use this role for external catalogs and fuzzy matching. The core handles matching, deduplication, cooldowns and persistence.

```http
GET /v1/lyrics/search?title=Song&artist=Artist&album=Album&duration=226&limit=6
```

```json
{"results": [LyricsResult, ...]}
```

### 5.8 lyrics.generate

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

### 5.9 metadata.search

```http
GET /v1/metadata/search?title=Song&artist=Artist&album=Album&duration=226&limit=5
```

```json
{"results": [MetadataResult, ...]}
```

### 5.10 artist.avatar

```http
GET /v1/artist/avatar?name=Artist%20Name&aliases=Alias1,Alias2
```

- `name` is required and carries the core-side artist name; `aliases` is an
  optional comma-separated list of alternate names (the core URL-encodes it).
- On success return image bytes directly with `Content-Type: image/jpeg`,
  `image/png` or `image/webp`.
- Images should be square with each side at least 64 pixels and at most 2048
  pixels. The core converts non-JPEG images to JPEG and caches them for cover
  serving.
- Plugins must fetch the image from upstream themselves and return bytes; do
  not return an image URL.
- Return `404` + `not_found` when there is no confident match instead of an
  uncertain image.

## 6. Core Behavior

- `capabilities` drives routing and admin display; the core still handles
  `unsupported` / `not_found` at runtime and degrades gracefully.
- Failure handling varies by capability; see §3.1 for retry and cooldown rules.
- Multi-backend fallback is a core concern; plugins do not know about each
  other.
- Artist portraits come from plugins declaring `artist.avatar`: the core owns
  concurrent lookups, candidate previews, cooldowns, JPEG conversion and
  writes. Automatic backfill never overwrites an admin-uploaded portrait and
  does not retry missing artists frequently.
- Playback, temporary previews and library downloads use `source.stream` only.
  The core probes plugin capability with `Range: bytes=0-0`: for Range-capable
  plugins it can proxy the original stream directly, stream-to-cache while
  serving, or feed the stream URL into the shared transcode service for
  progressive playback; otherwise it falls back to downloading the original
  bytes completely into the temporary cache. Codec/container probing, faststart
  remux, transcoding and client-facing `Range`/`Seek`/`ETag` are all owned by
  the core.
- Saving a track to the library (favorite, playlist addition or explicit admin
  download) reuses the cached original when present, writes tags and indexes
  the library file. Temporary cache expiry, capacity cleanup and later metadata
  scraping are entirely core responsibilities.
