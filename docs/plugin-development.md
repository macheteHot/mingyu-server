# Plugin Development Guide

This guide explains how to build a plugin for Mingyu Server. The full wire
contract is in [plugin-protocol.md](plugin-protocol.md).

## 1. What is a plugin?

A plugin is an independent HTTP service. It can be written in any language and
deployed separately from the core. The core:

- fetches `GET /v1/manifest` to discover identity, capabilities, URL patterns
  and `config_schema`
- renders the admin config form when `config_schema` is declared and injects
  the saved values with `POST /v1/init`
- requires `GET /v1/health` to be healthy before enabling the plugin
- calls only the endpoints declared in `capabilities`
- owns caching (link metadata, temporary playback, transcodes and covers), rate
  limiting, cooldowns, download persistence, library indexing, Range/Seek
  serving, proxy settings, deletion, and the admin UI

The core owns library downloads, playback and transcode caches, and their cleanup.
Do not duplicate these stores. Plugins may write logs, deployment files and runtime
working files in their own directories. Redact credentials, cookies, injected
values and signed URLs. Resolved URLs may be cached briefly in memory.

## 2. Minimal checklist

1. Listen on HTTP(S), e.g. `:9100`.
2. Implement `GET /v1/manifest` with `api_version: 1`.
3. Implement `GET /v1/health` returning `{"ok": true}` (mandatory).
4. Require `Authorization: Bearer <token>` on `/v1/*` when a token is configured.
   The core always sends the configured token; health checks may also be called
   without credentials by probes, so `/v1/health` may be public.
5. Implement the endpoints for the capabilities you declare.
6. Declare `url_patterns` if the plugin accepts pasted URLs.
   Also declare `source.resolve` to map links to canonical IDs cheaply.
7. Return protocol errors as JSON with correct HTTP status codes.
8. If you declare `config_schema`, implement `POST /v1/init`, return HTTP 428
   `not_initialized` on capability calls before init, and report
   `{"ok": false, "reason": "uninitialized"}` from `/v1/health` until
   initialized. Never persist injected configuration (see §6 for temporary files).
9. Optionally serve a settings page and declare `settings_url` (not needed when
   using `config_schema`).

## 3. Manifest

```json
{
  "api_version": 1,
  "id": "my_source",
  "label": "My Source",
  "prefix": "ms",
  "aliases": ["mysrc"],
  "capabilities": ["source.search", "source.meta", "source.resolve", "source.stream", "source.thumbnail"],
  "url_patterns": ["example.com", "*.example.net"],
  "settings_url": "/ui",
  "config_schema": [
    {"key": "cookie", "label": "Cookie", "type": "password", "required": true},
    {"key": "region", "label": "Region", "type": "select", "default": "cn",
     "options": [{"value": "cn", "label": "China"}, {"value": "overseas", "label": "Overseas"}]}
  ]
}
```

Rules:

- `config_schema` is a flat array supporting `key`, `label`, `type` (`text`,
  `textarea`, `password`, `number`, `select`, `boolean`), `required`, `default`, `options`,
  `min`/`max`, `placeholder` and `help`. Plugins without it configure themselves
  from deployment files/environment or `settings_url`.

- `id`, `prefix` and every alias must be globally unique among installed plugins.
- `prefix` must be lowercase alphanumeric.
- `api_version` is `1`.
- Unknown capability names are ignored by the core.
- The configured admin URL is `http://host:port`, optionally with a path prefix
  such as `https://example.com/mingyu`, but **without** `/v1`; the core appends
  `/v1/...` paths itself.

## 4. Capabilities and endpoints

| Capability | Method & path | Required | Notes |
|---|---|---|---|
| `source.search` | `GET /v1/source/search?q=&limit=` | for searchable sources | returns `{"tracks":[...]}` |
| `source.meta` | `GET /v1/source/meta?id=` | optional | returns one `Track` |
| `source.resolve` | `GET /v1/source/resolve?url=` | recommended for links | returns `{"id":"track-123"}` without fetching metadata |
| `source.stream` | `GET /v1/source/stream?id=` | for playable sources | returns the complete original audio bytes |
| `source.thumbnail` | `GET /v1/source/thumbnail?id=` | optional | image bytes |
| `source.lyrics` | `GET /v1/source/lyrics?id=` | optional | `{content, format, synced}` |
| `lyrics.search` | `GET /v1/lyrics/search?title=&artist=&album=&duration=&limit=` | lyrics plugin | returns `{"results":[LyricsResult]}` |
| `lyrics.generate` | `POST /v1/lyrics/generate` | optional | multipart `audio`, `title`, `artist`, `reference?`; returns `{content, format, synced}` |
| `metadata.search` | `GET /v1/metadata/search?title=&artist=&album=&duration=&limit=` | metadata plugin | returns `{"results":[MetadataResult]}` |
| `artist.avatar` | `GET /v1/artist/avatar?name=&aliases=` | optional | returns artist portrait image bytes |

### Choosing between `source.lyrics` and `lyrics.search`

One service may provide audio and general lyrics. Use `source.lyrics` only if
the canonical ID uniquely identifies a recording. A video ID associated with
a song title alone cannot establish that mapping. If you infer a match from
title, artist or duration in an external catalog, declare only `lyrics.search`
for that lookup.

- `source.lyrics`: the text must match the recording. With `synced: true`,
  timestamps must align with the playback timeline of the audio served for that
  ID. The core treats normalized content as an exact match and may cache it
  without matching again. Return `404 not_found` if uncertain; never guess.
- `lyrics.search`: search by title across sources and rank candidates by relevance.
  Artist and album refine the query; `duration` is a hint in seconds. The core
  handles matching, deduplication, cooldowns and persistence.

`song_id` is an optional opaque core library ID. Accept its absence and keep it
distinct from the source `id`. It is a query parameter on `source.lyrics`,
`lyrics.search` and `metadata.search`, and a multipart field on `lyrics.generate`.

### Track

```json
{
  "id": "track-123",
  "title": "Song title",
  "artist": "Artist",
  "album": "",
  "duration": 240,
  "cover_url": "",
  "page_url": "https://example.com/watch/track-123",
  "description": ""
}
```

- `id` and `title` are required. `duration` is in seconds; omit or use `0` only
  when duration is genuinely unknown (the core filters results that
  have no positive duration).
- `id` is opaque. Use a stable canonical ID that can later be passed to `meta`,
  `stream`, `lyrics` and `thumbnail`.
- If a source is link-only, omit `source.search` and declare `source.meta` +
  `source.stream` (and optionally `source.thumbnail`).

### source.search

```http
GET /v1/source/search?q=keywords&limit=10
```

Return at most `limit` results; filter invalid/duplicate entries yourself.

### source.meta / source.stream

```http
GET /v1/source/meta?id=track-123
```

Returns one `Track`. Plugins should also declare `source.resolve` so the core
can normalize pasted URLs to a stable canonical `id` and match the local library
before fetching metadata; keep that endpoint lightweight. Without
`source.resolve`, the core passes the raw URL as `id` when routing via
`url_patterns`: follow redirects and resolve it inside `source.meta`, then return
a stable canonical `id` and metadata. Later `stream` / `lyrics` / `thumbnail`
calls use the canonical `id`.

```http
GET /v1/source/stream?id=track-123
```

Without `Range`, returns the complete original audio bytes as a streaming `200`
response body with a suitable `Content-Type` (`audio/mp4`, `audio/mpeg`,
`audio/webm`, `audio/flac`, `audio/ogg`, ...). **Support for `Range` /
`Accept-Ranges` is strongly recommended**: the core probes with `Range: bytes=0-0`
and uses Range-capable streams for direct proxying, stream-to-cache and
progressive transcoding, which greatly reduces first-play latency; without
Range the core falls back to a complete download.

Implementation notes:

- For a single satisfiable GET range (`bytes=start-end`, `bytes=start-` or
  `bytes=-count`), return `206`, `Accept-Ranges: bytes`, `Content-Range` and
  the actual `Content-Length`. Clamp the end to the last byte.
- Ignore malformed or multiple ranges and return the full `200` response.
  For HEAD ignore Range (RFC 9110 §14.2); send full GET headers and no body.
- For an unsatisfiable range (start beyond the last byte or `bytes=-0`), return
  `416`, `Content-Range: bytes */<total>` and the JSON `invalid_request` envelope.
- For suffix ranges with unknown length, first try upstream HEAD or a
  `bytes=0-0` probe. If length remains unknown, a full `200` is allowed.
- if the upstream needs extra resolution, a short-lived in-memory cache of the
  resolved URL is optional (not a protocol requirement; must auto re-resolve
  when missing/expired and never be persisted to disk); do not re-resolve or
  start a full download for every Range/probe request;
- if upstream ignores Range and returns `200`, slice it into `206` when total
  length is known.

The core still owns probing, remux/transcoding when needed, temporary caching and
client-facing `Range`/`Seek`/`ETag`. Do not implement faststart, transcoding,
cache TTL/cleanup or library saving in the plugin. A plugin may have internal
upstream state, but must not rely on core callbacks or cache notifications.

### source.thumbnail

Return image bytes (`image/jpeg`, `image/png` or `image/webp`).

For thumbnail requests the core calls `source.thumbnail` when declared. Failure
does not trigger a `cover_url` retry on that plugin. Without this capability the
core can fetch `Track.cover_url` from cached metadata or `source.meta`.
Library downloads try `cover_url` first, then request a thumbnail if still missing
artwork. Ordinary online track results omit the raw URL; never embed secrets in it.

### artist.avatar

```http
GET /v1/artist/avatar?name=Artist%20Name&aliases=Alias1,Alias2
```

- `name` is required; `aliases` is optional and comma-separated
- On success return image bytes (`image/jpeg`, `image/png` or `image/webp`); square images with each side 64-2048 px are recommended
- Fetch the image from upstream yourself; do not return an image URL
- Return `404` + `not_found` when there is no confident match
- The core queries all plugins declaring this capability concurrently, previews candidates, converts to JPEG and writes the chosen portrait

## 5. Authentication, errors and timeouts

### Authentication

```http
Authorization: Bearer <token>
```

The token configured in the admin UI is sent on every `/v1/*` request and on
proxied settings-page requests. `/v1/health` may be called without a token by
container/platform probes; implement health with no auth requirement.

### Errors

Non-2xx responses use:

```json
{"error": {"code": "rate_limited", "message": "try later", "retry_after": 60}}
```

| code | Recommended HTTP status | Core behavior |
|---|---|---|
| `invalid_request` | 400 / 416 | invalid input or unsatisfiable range |
| `invalid_token` | 403 | missing or incorrect plugin Bearer token; check the connection settings |
| `auth_required` | 401 | upstream login or credentials required |
| `not_found` | 404 | hint / fallback |
| `not_initialized` | 428 | core runs `/v1/init` and retries once when config is complete |
| `rate_limited` | 429 | cooldown, optional `retry_after` seconds |
| `unavailable` | 503 | transient hint, retry later |
| `unsupported` | 501 | capability declined |
| `internal` | 500 | generic failure |

Never leak credentials, private URLs or full upstream responses in error
messages; the core shows the message to admins/users in hints. Log detailed
diagnostics on the plugin side.

### Timeouts and cancellation

Runtime deadlines depend on the caller (e.g. source search/meta/lyrics 15s,
resolve 10s, lyrics search client 20s). Full streams follow the core download
deadline. Stop upstream work on cancellation or disconnect.

## 6. Configuration and health

### Configuration injection (`/v1/init`)

`POST /v1/init` receives `{"config": {...}}` once the core has a complete
config for a plugin declaring `config_schema`. Respond `200 {"ok": true}`, or
`400` + `invalid_request` (optionally with `fields`) when the config is invalid.
The call is idempotent and replaces the in-memory config; the plugin must not
persist it. Before init, capability endpoints return HTTP 428 with
`{"error": {"code": "not_initialized", "message": "..."}}`.

The core sends `EffectiveConfig`: declared keys only, normalized values and
defaults applied. Empty optional keys may be absent. Accept missing keys and
never persist injected config. If a subprocess requires a file, use a private
temporary directory (`0700`) and a `0600` file. Remove it after use, on config
replacement and at shutdown; clean up crash leftovers on startup. Never depend
on the file surviving a restart.

Example HTTP 400 response:

```json
{"error":{"code":"invalid_request","message":"Invalid configuration","fields":{"region":"Unsupported region","cookie":"Required"}}}
```

### Health check

`GET /v1/health` must return `200` with `{"ok": true}` (and optionally a
`version` string). Before `/v1/init` has delivered a config, return
`{"ok": false, "reason": "uninitialized"}`. Any failure, non-200, or other
`{"ok": false}` marks the plugin unavailable and excludes its capabilities; no
custom health URL is supported.

`HealthResult.message` is an optional diagnostic string shown on failures by the checker. Omit secrets.

## 7. Settings page (optional)

Declare `settings_url` (e.g. `"/ui"`) if the plugin needs its own admin page.
This is intended for complex plugins without `config_schema` (for example ones
configured from deployment files).

- The core exposes it at `/plugins/<id>/...` after admin authentication and
  reverse-proxies it to `<base_url><settings_url>/...` while injecting the
  plugin bearer token.
- The page must use **relative URLs** (e.g. `api/cookies`) so it works under the
  `/plugins/<id>/` prefix.
- The core does not forward the core session cookie; the plugin page cannot
  access core APIs.
- Store plugin-specific secrets/settings inside the plugin's own data directory
  or service, never in the core database.

## 8. Reference implementation pattern (TypeScript)

The minimal example below uses Node.js 22+ and `tsx`; any language that implements the same HTTP contract works. Save it as `server.ts` and run it with `PLUGIN_TOKEN=test-token PORT=9100 npx tsx server.ts`.

```ts
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http'

type Track = {
  id: string
  title: string
  artist: string
  album?: string
  duration: number
  cover_url?: string
  page_url?: string
  description?: string
}

const token = process.env.PLUGIN_TOKEN ?? ''
const port = Number(process.env.PORT ?? 9100)

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' })
  res.end(JSON.stringify(body))
}

function fail(res: ServerResponse, status: number, code: string, message: string) {
  json(res, status, { error: { code, message } })
}

function authorized(req: IncomingMessage) {
  return !token || req.headers.authorization === `Bearer ${token}`
}

function requestURL(req: IncomingMessage) {
  return new URL(req.url ?? '/', `http://${req.headers.host ?? 'localhost'}`)
}

const manifest = {
  api_version: 1,
  id: 'example',
  label: 'Example',
  prefix: 'ex',
  capabilities: ['source.search', 'source.meta', 'source.stream'],
  url_patterns: ['example.com'],
}

const server = createServer(async (req, res) => {
  const method = req.method ?? 'GET'
  const { pathname, searchParams } = requestURL(req)

  if (method === 'GET' && pathname === '/v1/health') {
    return json(res, 200, { ok: true })
  }
  if (!authorized(req)) {
    return fail(res, 403, 'invalid_token', 'invalid token')
  }
  if (method === 'GET' && pathname === '/v1/manifest') {
    return json(res, 200, manifest)
  }
  if (method === 'GET' && pathname === '/v1/source/search') {
    const q = searchParams.get('q')?.trim() ?? ''
    const limit = Math.min(Math.max(Number(searchParams.get('limit') ?? 10), 1), 50)
    const tracks: Track[] = q
      ? [{ id: 'track-123', title: `Result for ${q}`, artist: 'Artist', duration: 240 }]
      : []
    return json(res, 200, { tracks: tracks.slice(0, limit) })
  }
  if (method === 'GET' && pathname === '/v1/source/meta') {
    const id = searchParams.get('id') ?? ''
    if (!id) return fail(res, 400, 'invalid_request', 'missing id')
    const track: Track = { id, title: 'Song title', artist: 'Artist', duration: 240 }
    return json(res, 200, track)
  }
  if (method === 'GET' && pathname === '/v1/source/stream') {
    const id = searchParams.get('id') ?? ''
    if (!id) return fail(res, 400, 'invalid_request', 'missing id')
    const upstream = await fetch(`https://cdn.example.net/audio/${encodeURIComponent(id)}`)
    if (!upstream.ok || !upstream.body) {
      return fail(res, 502, 'unavailable', 'upstream audio unavailable')
    }
    res.writeHead(200, {
      'Content-Type': upstream.headers.get('content-type') ?? 'application/octet-stream',
    })
    for await (const chunk of upstream.body as AsyncIterable<Uint8Array>) {
      res.write(chunk)
    }
    res.end()
    return
  }

  // Register /v1/source/thumbnail, lyrics and metadata handlers here when the
  // manifest declares those capabilities.
  return fail(res, 404, 'not_found', 'not found')
})

server.listen(port, '127.0.0.1', () => {
  console.log(`plugin listening on http://127.0.0.1:${port}`)
})
```

Use a streaming response for `source.stream`; strongly prefer implementing `Range`/`HEAD` support and caching the resolved upstream URL (for example `Range: bytes=0-0` -> `206`) so the core can probe and stream/transcode progressively. You do not need faststart or transcoding. Always URL-encode query values (`?id=` may be an entire URL when routed by `url_patterns`).

## 9. Local testing

```bash
export PLUGIN_TOKEN=test-token
PLUGIN_TOKEN=test-token PORT=9100 npx tsx server.ts

curl -s http://127.0.0.1:9100/v1/health
curl -s -H "Authorization: Bearer test-token" http://127.0.0.1:9100/v1/manifest
curl -s -H "Authorization: Bearer test-token" \
  "http://127.0.0.1:9100/v1/source/search?q=test&limit=5"
curl -s -H "Authorization: Bearer test-token" \
  "http://127.0.0.1:9100/v1/source/meta?id=track-123"
curl -s -H "Authorization: Bearer test-token" \
  -o /tmp/plugin-stream.bin \
  "http://127.0.0.1:9100/v1/source/stream?id=track-123"
```

### Consistency checker CLI

Run the protocol checker before adding the plugin to the core. It validates the
manifest, checks auth and health (with and without token), exercises
`config_schema` and init idempotency, then checks capabilities with sample
inputs, including stream Range support.

When initial health reports `uninitialized`, the checker probes capabilities for
`428 not_initialized` **before init**, even with complete defaults. Check init
state before parsing inputs (the generation probe sends no audio). If already
initialized this check is skipped; use a fresh instance to exercise it.
Normal capability tests resume after successful init. Default checker timeouts:

| Request | Timeout |
|---|---|
| health | 5s |
| manifest, init, 428 probes | 10s |
| source.search, source.resolve, source.meta, source.lyrics, source.thumbnail, lyrics.search | 15s |
| metadata.search, artist.avatar | 10s |
| source.stream (Range) | 20s |
| lyrics.generate | 10min |

`-timeout` overrides normal capability checks only. Full downloads use the core download timeout.
With a configured token, the checker warns if an unauthenticated manifest request
does not return `403 invalid_token`; `-strict` treats this as a failure.

```bash
# basic check (token defaults to $PLUGIN_TOKEN)
go run ./cmd/plugin-check -token test-token http://127.0.0.1:9100
# or via the wrapper script
./scripts/plugin-check.sh -token test-token http://127.0.0.1:9100

# plugins with config_schema
go run ./cmd/plugin-check -token test-token \
  -config '{"cookie":"...","region":"cn"}' http://127.0.0.1:9100
go run ./cmd/plugin-check -token test-token \
  -set cookie=... -set concurrency=2 http://127.0.0.1:9100
go run ./cmd/plugin-check -token test-token -config @config.json http://127.0.0.1:9100

# provide sample inputs for capability checks
go run ./cmd/plugin-check -token test-token \
  -query '夜曲' -link 'https://example.com/watch?v=123' \
  -title '夜曲' -artist '周杰伦' -audio ./sample.wav \
  http://127.0.0.1:9100
```

Useful flags: `-track-id`, `-album`, `-duration`, `-aliases`, `-limit`,
`-timeout`, `-json` (machine-readable report), `-strict` (treat warnings as
failure). Exit code is `0` when there are no failures, `1` otherwise.

Then open Mingyu admin → System → Plugins, add `http://127.0.0.1:9100` and the token,
and verify the plugin card shows healthy with the expected capability tags. If
it is a source plugin, enable it and set its order in Sources.

## 10. Deployment notes

One process serves one manifest (one `id`/`prefix`). Run multiple services or
separate ports for multiple plugin kinds.

The core fetches manifests at startup, on plugin reload and when adding or editing
a connection. After an upgrade, reload plugins or restart the core to discover new
capabilities. A manual health check uses the cached manifest. Health checks run
on discovery/configuration and on demand; there is no guaranteed polling interval.
HTTPS uses normal certificate and hostname verification. For a private CA, install
its root in the core runtime’s trust store. There is no per-plugin CA setting.

The plugin client does not automatically retry 503 or 429. Cooldowns depend on
the caller: lyrics search honors positive `retry_after` seconds (default 10 min).
For `428 not_initialized` with complete config, the client initializes and retries once.

- Bind the plugin to loopback/private network; do not expose it publicly. Use a
  long random bearer token shared with the admin UI.
- Every service should log enough context for debugging but never log tokens or
  user cookies.
- Health checks are mandatory. If a required credential or authorization is
  missing, keep `/v1/health` healthy and return `auth_required` from the
  affected capability endpoints; the core will show a hint instead of hiding the
  plugin.
- Version changes: keep `/v1` paths compatible; add fields instead of renaming
  or removing them.
