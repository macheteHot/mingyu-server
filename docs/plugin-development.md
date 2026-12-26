# Plugin Development Guide

This guide explains how to build a plugin for Mingyu Server. The full wire
contract is in [plugin-protocol.md](plugin-protocol.md).

## 1. What is a plugin?

A plugin is an independent HTTP service. It can be written in any language and
deployed separately from the core. The core:

- fetches `GET /v1/manifest` to discover identity, capabilities and URL patterns
- requires `GET /v1/health` to be healthy before enabling the plugin
- calls only the endpoints declared in `capabilities`
- owns caching, rate limiting, cooldowns, download persistence, library indexing,
  proxy settings, deletion, and the admin UI

Plugins only handle source I/O and map source data into the protocol shapes. Plugins never share a database or filesystem with the core.

## 2. Minimal checklist

1. Listen on HTTP(S), e.g. `:9100`.
2. Implement `GET /v1/manifest` with `api_version: 1`.
3. Implement `GET /v1/health` returning `{"ok": true}` (mandatory).
4. Require `Authorization: Bearer <token>` on `/v1/*` when a token is configured.
   The core always sends the configured token; health checks may also be called
   without credentials by probes, so `/v1/health` may be public.
5. Implement the endpoints for the capabilities you declare.
6. Declare `url_patterns` if the plugin accepts pasted URLs.
7. Return protocol errors as JSON with correct HTTP status codes.
8. Optionally serve a settings page and declare `settings_url`.

## 3. Manifest

```json
{
  "api_version": 1,
  "id": "my_source",
  "label": "My Source",
  "prefix": "ms",
  "aliases": ["mysrc"],
  "capabilities": ["source.search", "source.meta", "source.resolve", "source.stream", "source.thumbnail", "source.stored"],
  "url_patterns": ["example.com", "*.example.net"],
  "settings_url": "/ui"
}
```

Rules:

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
| `source.meta` | `GET /v1/source/meta?id=` | for playback/refs | returns one `Track` |
| `source.resolve` | `GET /v1/source/resolve?id=` | for playable sources | returns `{url, headers?, expires_at?}` |
| `source.stream` | `GET /v1/source/stream?id=` | optional fallback | audio bytes, must support `Range` |
| `source.thumbnail` | `GET /v1/source/thumbnail?id=` | optional | image bytes |
| `source.stored` | `POST /v1/source/stored` | optional | core notifies after a downloaded track is stored in the library; JSON body `{"id":"..."}` |
| `source.lyrics` | `GET /v1/source/lyrics?id=` | optional | `{content, format, synced}` |
| `lyrics.search` | `GET /v1/lyrics/search?title=&artist=&album=&duration=&limit=` | lyrics plugin | returns `{"results":[LyricsResult]}` |
| `lyrics.generate` | `POST /v1/lyrics/generate` | optional | multipart `audio`, `title`, `artist`, `reference?`; returns `{content, format, synced}` |
| `metadata.search` | `GET /v1/metadata/search?title=&artist=&album=&duration=&limit=` | metadata plugin | returns `{"results":[MetadataResult]}` |

A plugin can combine multiple capabilities in one service (for example a source
that also returns its own lyrics). The UI lists available sources for each role
based on capabilities.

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
- `id` is opaque. Use a stable ID that can later be passed to `meta`, `resolve`,
  `stream` and `thumbnail`.
- If a source is link-only, omit `source.search` and declare `source.meta` +
  `source.resolve` (and optionally `source.stream`/`source.thumbnail`).

### source.search

```http
GET /v1/source/search?q=keywords&limit=10
```

Return at most `limit` results; filter invalid/duplicate entries yourself.

### source.meta / source.resolve

```http
GET /v1/source/meta?id=track-123
GET /v1/source/resolve?id=track-123
```

`resolve` response:

```json
{
  "url": "https://cdn.example.net/audio.m4a",
  "headers": {"X-Audio-Token": "..."},
  "expires_at": "2026-12-26T12:00:00Z"
}
```

`headers` are applied by the core when fetching the media URL. `expires_at`
(RFC 3339) controls how long the core caches the resolved URL; without it the
core uses a short default TTL.

### source.stream

Must honor `Range` requests and return `200`/`206`/`416` with
`Content-Type`, `Content-Length` and `Accept-Ranges` where applicable. The core
uses it only when the resolved URL cannot be played directly.

### source.thumbnail

Return image bytes (`image/jpeg`, `image/png` or `image/webp`).

### source.stored

If the plugin needs to release temporary resources after the core has stored a
downloaded track, declare `source.stored` and implement:

```http
POST /v1/source/stored
Content-Type: application/json

{"id":"track-123"}
```

The core calls this best-effort after a new download is indexed into the
library. Non-2xx responses or timeouts do not roll back the stored track; a
failed notification is retried once on the next request to the same plugin until
it succeeds.

## 5. URL routing (`url_patterns`)

If a plugin accepts pasted URLs, declare `url_patterns` in the manifest:

- **Host pattern**: `example.com` matches `example.com` and any subdomain
  (`www.example.com`, `m.example.com`). `*.example.net` matches subdomains of
  `example.net`.
- **Generic pattern**: `*` matches any `http(s)` URL. It is a lower-priority
  fallback and loses to any specific host pattern.
- Multiple matching plugins are ordered by specificity first, then by the
  configured source order (default source first, then source definition order).
- When a URL matches, the core calls `GET /v1/source/meta?id=<url-encoded URL>`
  with the raw URL as `id`. Return a normalized `Track`:
  - `id` may be the canonical internal ID (preferred) or the original URL.
  - All later `resolve` / `stream` / `thumbnail` / download calls use the
    returned `id`.
  - If the plugin needs to follow redirects or parse a short link, do that
    inside the plugin during `meta`.
- Declaring `url_patterns` implies `source.meta` must be implemented.
- Plugins without `url_patterns` never receive URL routing.

Core behavior:

- Pasted URLs in the search box are routed through the same matching rules,
  before falling back to link-only plugins.
- Direct audio file links (`.mp3`, `.m4a`, `.flac`, ...) are still handled as
  direct audio before generic URL fallback.

## 6. Authentication, errors, limits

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
| `invalid_request` | 400 | surface error |
| `auth_required` | 401/403 | hint: login required |
| `not_found` | 404 | hint / fallback |
| `rate_limited` | 429 | cooldown, optional `retry_after` seconds |
| `unavailable` | 503 | transient hint, retry later |
| `unsupported` | 501 | capability declined |
| `internal` | 500 | generic failure |

Never leak credentials, private URLs or full upstream responses in error
messages; the core shows the message to admins/users in hints. Log detailed
diagnostics on the plugin side.

### Timeouts and cancellation

The core passes a request context and applies per-capability timeouts (search /
meta / resolve ~15s, metadata ~10s, chat not applicable, lyrics generation up to
10 minutes). Respect cancellation of the incoming request and stop upstream
work when the client disconnects.

### Health check

`GET /v1/health` must return `200` with `{"ok": true}` (and optionally a
`version` string). Any failure, non-200, or `{"ok": false}` marks the plugin
unavailable and excludes its capabilities; no custom health URL is supported.

## 7. Settings page (optional)

Declare `settings_url` (e.g. `"/ui"`) if the plugin needs its own admin page.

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
  capabilities: ['source.search', 'source.meta', 'source.resolve'],
  url_patterns: ['example.com'],
}

const server = createServer(async (req, res) => {
  const method = req.method ?? 'GET'
  const { pathname, searchParams } = requestURL(req)

  if (method === 'GET' && pathname === '/v1/health') {
    return json(res, 200, { ok: true })
  }
  if (!authorized(req)) {
    return fail(res, 401, 'auth_required', 'invalid token')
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
  if (method === 'GET' && pathname === '/v1/source/resolve') {
    const id = searchParams.get('id') ?? ''
    if (!id) return fail(res, 400, 'invalid_request', 'missing id')
    return json(res, 200, {
      url: `https://cdn.example.net/audio/${encodeURIComponent(id)}.m4a`,
      expires_at: new Date(Date.now() + 300_000).toISOString(),
    })
  }

  // Register /v1/source/stream, /v1/source/thumbnail, lyrics and metadata
  // handlers here when the manifest declares those capabilities.
  return fail(res, 404, 'not_found', 'not found')
})

server.listen(port, '127.0.0.1', () => {
  console.log(`plugin listening on http://127.0.0.1:${port}`)
})
```

Use a streaming response for `source.stream`, and always URL-encode query values (`?id=` may be an entire URL when routed by `url_patterns`).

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
  "http://127.0.0.1:9100/v1/source/resolve?id=track-123"
```

Then open Mingyu admin → System → Plugins, add `http://127.0.0.1:9100` and the token,
and verify the plugin card shows healthy with the expected capability tags. If
it is a source plugin, enable it and set its order in Sources.

## 10. Deployment notes

- One process serves one manifest (one `id`/`prefix`). Run multiple services or
  separate ports for multiple plugin kinds.
- Keep the service stateless (or use its own local data directory); the core
  retries and caches requests.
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
