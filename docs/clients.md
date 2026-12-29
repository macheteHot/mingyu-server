# Clients and APIs

Mingyu client repository and feedback: <https://github.com/macheteHot/mingyu-client>.

Mingyu Server exposes these HTTP API surfaces:

| Surface | Status | Audience |
|---|---|---|
| `/api/v1/*` | **Active** | First-party clients on iOS, Android, Web and future desktop/scripts, including `GET /api/v1/stats` for external dashboard widgets. Pure JSON, standard HTTP status codes, signed media URLs. Full contract: [api-v1.md](api-v1.md); rendered docs: `/api/docs/`; spec: [openapi.yaml](openapi.yaml). |
| `/api/admin/*` | Legacy Web admin API | Administrative operations of the built-in Web app (dashboard overview, AI/clean/lyrics admin, sources/plugins, users and other-user tokens, library status/scan/SSE/cover uploads/organize/track edit/delete/lock, Downloads panel, library maintenance). Admin operations stay here until a separate admin contract is designed. User-facing Web pages use `/api/v1`. |

`/api/v1` is the only public client API.

---

## First-party API v1 (`/api/v1`)

See [api-v1.md](api-v1.md) for the complete contract, endpoint index, data
models and error table. That document, `docs/openapi.yaml` and
`internal/apidocs/openapi.json` are generated from route metadata (`make docs`;
verify with `make docs-check`) — do not hand-edit them. Key points:

- **Client setup**: create a token in **Profile** (plaintext is shown once;
  revoke and recreate if lost). Call `/api/v1/*` with
  `Authorization: Bearer <token>` or `X-API-Key: <token>`; same-origin Web
  sessions use the `oms_session` cookie instead. Server URL plus `/api/v1` is
  the API root.
- **Web SPA consumer**: the built-in Web app uses `/api/v1` for all
  user-facing pages and features: auth boot (`/api/v1/server/info` +
  `/api/v1/me`), dev login/logout, avatar upload/delete
  (`/api/v1/me/avatar`), token management (`/api/v1/me/tokens`), playback
  streaming (`/api/v1/songs/{id}/stream?quality=original`), covers
  (`/api/v1/covers/{id}`, where album/artist `coverArt`/`cover` ids carry a
  `<id>~<16-hex-content-hash>` suffix for immutable caching), scrobble/now-playing
  (`/api/v1/playback/scrobble`, `/api/v1/playback/now-playing`), lyrics
  (`/api/v1/songs/{id}/lyrics` with `?lang=`/`Accept-Language` source+translation
  negotiation, `translationRequest` approval/queue state, source/version/request
  metadata and `POST /api/v1/songs/{id}/lyrics/request` with `observedVersion`),
  home/listening (`/api/v1/me/listening`,
  `/api/v1/me/frequent-artists`, `/api/v1/me/stars`), library browse
  (`/api/v1/library/browse`), player queue (`/api/v1/player/queue`), search
  (`/api/v1/search`), private FM (`/api/v1/fm`), playlists
  (`/api/v1/playlists...`, covers via `/api/v1/playlists/{id}/cover` and
  `/api/v1/covers/pl-<id>`), smart playlists (`/api/v1/smart-playlists`) and
  favorites (`/api/v1/favorites/songs/{id}`, including virtual ids).
- **Web extension routes**: v1 includes the Web compatibility routes declared
  in `internal/apiv1/web_*_routes.go` — dev-login/logout,
  `me/avatar` POST/DELETE, `me/listening`, `me/stars`, `me/frequent-artists`,
  `me/tokens`, playlist cover upload/delete, `smart-playlists`, `fm`,
  `library/browse` and `player/queue`. They are part of the v1 contract and
  documented in generated [api-v1.md](api-v1.md). Administrative UI operations
  remain on the legacy `/api/admin/*` API.
- **Authentication**: `Authorization: Bearer <token>` or `X-API-Key: <token>`
  for native apps/scripts; same-origin `oms_session` cookie (built-in
  server-side session in builtin mode, signed session cookie in dev mode) for Web. Long-lived tokens are never put in URLs. Built-in
  mode is zero-password: `GET /api/v1/server/info` advertises `auth.mode =
  "builtin"` plus Passkey/TOTP/recovery/invite capabilities; registration is
  invite-only (`POST /api/v1/auth/invite/check`, `/register/start`,
  `/register/finish`); login uses `/api/v1/auth/passkey/login/start|finish`,
  `/api/v1/auth/totp/login` or `/api/v1/auth/recovery/login`. Security
  management lives at `/api/v1/me/security`, `/api/v1/me/passkeys*`,
  `/api/v1/me/totp*`, `/api/v1/me/recovery/regenerate` and
  `/api/v1/me/sessions*`; recovery-login sessions must finish
  `/api/v1/auth/rebind/complete` before normal endpoints. Dev-mode Web login
  uses `POST /api/v1/auth/dev-login`; `POST /api/v1/auth/logout` revokes the
  session and clears the cookie. See the generated [api-v1.md](api-v1.md) for
  request/response DTOs.
- **Web → App login handoff**: the logged-in Web home page shows a scheme QR
  and an open button (`mingyu://login?server=<percent-encoded origin>&code=<code>`).
  The page creates the code with `POST /api/v1/auth/app-handoff` (same-origin
  session auth; optional `{name}`, defaults to `empty`; returns `code`,
  `serverUrl` and `expiresAt`; TTL 120 seconds). The native App scans/opens the
  scheme URL and calls the public `POST /api/v1/auth/app-handoff/exchange`
  with `{code}` plus optional `{name}` to override the token name (IP
  rate-limited) to atomically consume the one-time code and receive a new
  long-lived client token (`token`, `tokenId`, `username`, `expiresAt: null`). Invalid, expired and reused codes all return `401`;
  long-lived tokens are never placed in URLs. `GET /api/v1/server/info`
  advertises `auth.appHandoff = true`.
- **Media**: `GET /api/v1/songs/{id}/playback?quality=...` returns the actual
  direct/transcode/online decision plus short-lived signed `streamUrl` and
  `downloadUrl`; `POST /api/v1/media-url` mints signed URLs for other loaders.
  Signed URLs carry `uid`/`exp`/`sig` (HMAC-SHA256) and work in header-less
  players, browser media elements, widgets and downloaders.
- **Range and metadata headers**: audio/image endpoints use standard HTTP Range
  (`206`/`416`, `Content-Range`, `Content-Length`, `Accept-Ranges: bytes`,
  `ETag`, `Last-Modified`, `HEAD`, `304`) and audio responses include
  `X-Mingyu-Format`, `X-Mingyu-BitRate`, `X-Mingyu-SampleRate`,
  `X-Mingyu-Size`, `X-Mingyu-Transcoded` describing the actual output.
- **No legacy protocol leakage**: no XML envelopes, `.view` suffix, `v`/`c`/`f`
  parameters, synthetic command rows or legacy numeric error codes.
- **Localized errors**: `/api/v1` error `message` values follow the request
  `Accept-Language` header (`zh` or `en`, default `en`); the Web SPA sends the
  language saved in its UI preference and native clients should send the user's
  recorded app language. `code` stays machine-readable and unchanged across
  languages, and additional languages can be added through the error message
  catalogs in `internal/apiv1/error_i18n.go`.

The API docs Web page is served at `/api/docs/` and is public; it renders the
embedded OpenAPI 3.1 specification ([openapi.yaml](openapi.yaml)) with search
and endpoint reference.

---

## Library and playback statistics API (`/api/v1/stats`)

A small read-only API intended for widgets/dashboards such as HomePanel (this
was the old “music stats” integration). It uses the standard `/api/v1`
Bearer/API-key authentication and is documented in the generated
[api-v1.md](api-v1.md):

```http
GET /api/v1/stats
Authorization: Bearer <token>
```

Missing/invalid tokens return the standard v1 JSON `401` error. Responses use
`Cache-Control: private, no-store`.

`GET /api/v1/stats` returns:

```json
{
  "songs": 14741,
  "albums": 1586,
  "todayPlays": 12,
  "activeListeners": 1,
  "nowPlaying": [
    {
      "title": "Nocturne",
      "artist": "Jay Chou",
      "coverUrl": "/api/v1/covers/al-123~3fa9c1d2a8b04e11",
      "positionSec": 32.5,
      "durationSec": 226,
      "updatedAt": "2026-12-22T03:20:00Z",
      "sessionId": "ios-1",
      "client": "ios"
    }
  ]
}
```

- `todayPlays` counts plays on the Beijing calendar day; `null` when the
  current day has no counter row yet.
- `activeListeners` counts the authenticated caller's recent playing
  `now_playing` sessions (Web player or `/api/v1/playback/now-playing`, fresher
  than 45 seconds), not unique users; other users' sessions are never included.
- `nowPlaying` returns up to 3 live cards for the authenticated caller;
  `coverUrl` is only present when the cover is available and points to
  `/api/v1/covers/{albumID}~{hash}`. `sessionId` and `client` distinguish
  concurrent sessions of the same user.
- Aggregate counts are cached 15 seconds while someone is playing and 60
  seconds when idle.
- `GET /api/v1/covers/{id}` serves the JPEG cover with the same token. Album
  and artist cover ids include a content-hash suffix; matching versioned URLs
  return `Cache-Control: public, max-age=31536000, immutable`, unversioned ids
  keep `max-age=86400`, and replacing the file changes the suffix so clients
  only refetch after an actual cover change.

`GET /api/v1/me/listening/stats` returns the caller's actual listened time
aggregated from scrobble events: `totalListenedMs`, `todayListenedMs` (current
Beijing day) and `byDay` (`day`, `listenedMs`, `plays`). Durations are integer
milliseconds; `plays` counts completed events only. Optional query parameters:
`from`/`to` are inclusive Beijing `YYYY-MM-DD` dates (default last 30 days, max
366 days) and `songId` filters all values to one track.

`POST /api/v1/playback/now-playing` accepts optional `sessionId` (default
`default`) and `client` (default `api-v1`), plus optional `state`
(`playing`/`paused`/`stopped`, overriding `isPlaying`). Sessions are stored
independently per user: pausing or stopping one session does not affect other
sessions, and repeating a heartbeat for the same session updates that row.
`state: "stopped"` deletes only the caller's session (and does not require a
`songId`). Old clients omitting the new fields keep the default session.

`POST /api/v1/playback/scrobble` accepts optional `listenedSec` (0–86400) in
addition to `songId`, `playedAt`, `completed` and `eventId`. Every unique event
contributes its `listenedSec` to listening stats regardless of `completed`;
duplicates with the same `eventId` are accepted without adding play count or
duration again, and clients omitting the field behave as before.
Retry a failed or interrupted submission with the same `eventId`. SQLite commits
the event and its completed-play counters together.

Reverse proxies must let `/api/v1/*` reach the backend and keep unauthenticated
errors as JSON `401`, not an HTML login redirect; the backend enforces the token itself.

---

## Playlists

Playlists are private per account. `GET /api/v1/playlists` lists only the
caller's own playlists and `GET /api/v1/playlists/{id}` returns 404 for foreign
or missing playlists. There are no playlist share links, shared-playlist views,
public playlist payloads or share tokens. The caller's own read-only `AI Picks`
playlist is exposed through `/api/v1/fm` and playlist responses. Playback from
playlists is recorded normally with no per-playlist play-count ownership rules.

---

## Media streaming, Range and signed URLs

Audio/image endpoints under `/api/v1` follow standard HTTP Range semantics:
`Accept-Ranges: bytes`, `Content-Length` when known, `ETag` and `Last-Modified`;
matching `If-None-Match` returns `304`; `Range: bytes=0-1` returns `206` with
`Content-Range: bytes 0-1/<total>` and `Content-Length: 2`; suffix ranges work;
unsatisfiable ranges return `416` with `Content-Range: bytes */<total>`.
Progressive 200 output is currently enabled only for `format=mp3`. For an
uncached mp3 transcode, a plain non-AVPlayer `GET`, open-ended
`Range: bytes=0-`, or explicit `?progressive=1` streams the growing output as
`200` without `Content-Length`, `Content-Range`, `ETag` or `X-Mingyu-Size`
until the job completes; the body always starts at byte 0. AVPlayer requests
(`Range: bytes=0-1`, `Icy-Metadata`, `X-Playback-Session-Id` or AppleCoreMedia
UA) wait for the completed cache and receive exact `206`/`200` headers. Other
output formats (`flac`, `aac`, `opus`, `wav`) wait for the completed cache and
return exact `206`/`200`/`416` responses with `Content-Length`, `Content-Range`,
`ETag` and `Last-Modified`. Other finite `Range` requests, `HEAD` and
conditional requests also wait for the completed cache so totals,
`Content-Range` and validators are exact; once cached, every request is served
from the file with full Range support (`bytes=0-1` returns exact `206`). All
requests share one transcode job, so an AVPlayer probe followed by playback runs
ffmpeg only once and later progressive clients catch up from offset 0. A failed
progressive stream aborts
the connection instead of ending normally. While a transcode is still running,
finite seek/ranges wait for the shared job, so seek latency equals the remaining
transcode time. Source
tracks that are already downloaded use the local file; while a first-play proxy
or plugin temporary song cannot support a requested range it answers explicitly
(`Accept-Ranges: none` + `503` for a Range request) instead of returning an
unseekable `200`.

`POST /api/v1/songs/{id}/prewarm` (authenticated JSON request body `{"quality":"320"}`)
starts or reuses a background transcode job without waiting for ffmpeg and returns
`{"state":"started|queued|running|cached|skipped","mode":"transcode|direct|online",...}`.
Prewarm jobs are low priority behind foreground stream requests, are limited to
one pending task per user, and never record playback/now-playing/scrobble
activity or download semantics.

Audio responses carry the actual output metadata:

| Header | Value |
|---|---|
| `X-Mingyu-Format` | output container suffix, e.g. `mp3`, `m4a`, `flac`, `ogg` |
| `X-Mingyu-BitRate` | bitrate in kbps when known |
| `X-Mingyu-SampleRate` | sample rate in Hz when known |
| `X-Mingyu-Size` | total body size in bytes (same as `Content-Length`) |
| `X-Mingyu-Transcoded` | `true` when this response came from transcoding |

`POST /api/v1/media-url` (normal authenticated `/api/v1` request) mints a
short-lived signed URL for media loaders:

- `type`: `stream` (default), `download`, `cover` or `avatar`
- resource parameters: `id` (required for stream/download/cover), `format`,
  `maxBitRate`, `timeOffset`, `size`, `estimateContentLength`
- `ttl`: optional seconds; default 3600, clamped to 60–86400

Signed URLs carry `uid`, `exp` and `sig` (HMAC-SHA256 bound to endpoint, user,
expiry and resource parameters) instead of a long-lived token. Media endpoints
accept a valid signed URL without other credentials; invalid or expired
signatures return HTTP 401 JSON. Media endpoints also accept `Authorization:
Bearer` and `X-API-Key`.

## User avatar

`GET /api/v1/me/avatar` and `PUT`/`POST /api/v1/me/avatar` manage the
authenticated user's own avatar JPEG. Responses include `ETag` and
`Last-Modified`; matching `If-None-Match` returns `304 Not Modified`. When no
avatar exists the endpoint returns JSON `404`. Avatars are stored at
`AppDataPath/avatars/<userID>.jpg`, and `/api/v1/me` reports `hasAvatar` and
`avatarVersion` (file mtime in Unix ms).
