# Features and behavior

This document describes Mingyu Server's current behavior. The audio source,
lyrics and metadata integrations are provided by first-party plugins; see
[plugin-protocol.md](plugin-protocol.md) and [plugin-development.md](plugin-development.md).

## Architecture

- **Backend**: a static Go binary that serves the JSON API on port `4533`.
  The supplied Compose file runs that binary in an Alpine container and installs
  ffmpeg at startup.
- **Frontend**: static files built from `web/` and served by Caddy/nginx, which
  also proxy `/api/*`, `/healthz`, `/logout` and `/.well-known/*` to the backend.
- **First-party plugins**: independent services discovered through `/v1/manifest`,
  with mandatory `/v1/health` checks. They provide the audio source, lyrics and
  metadata integrations and are configured in the admin UI.
- **Storage**: embedded SQLite (`AppDataPath/mingyu.db`, WAL mode) plus the
  library directory. Run one server process per database and keep it on local
  storage.

## Client interfaces

- `/api/v1/*` is the public JSON API for first-party clients and scripts:
  token/API-key/session authentication, signed media URLs, library browsing,
  search, playback events, lyrics, playlists, smart playlists, private FM and
  stats. See [clients.md](clients.md) and [api-v1.md](api-v1.md).
- `/api/admin/*` serves the built-in Web admin pages: library maintenance, AI
  model settings, lyrics admin, metadata settings, source settings, plugin
  management and user management.
- The generated OpenAPI document is available at `/api/docs/` when enabled.

## Web interface

Users and admins have separate sidebars; admins enter the admin area with
**Open Admin** and return with **Back to Player**.

| View | Group | Pages |
|---|---|---|
| User | Discover | Home, Search, Private FM |
| User | My Music | Liked Songs, Recently Played, Library, Playlists |
| User | Account | Profile, Help |
| Admin | Content | Dashboard, Library Admin, Low Bitrate, Lyrics, Metadata, Sources |
| Admin | System | Models, Plugins, Users |

## Library and playback

- Incremental local scans, automatic organization, cover/lyric sidecars,
  metadata editing and locking.
- Direct local streaming or shared ffmpeg transcode cache, HTTP Range/ETag and
  signed media URLs.
- Source tracks are played from a core-managed temporary playback cache
  (`AppDataPath/cache/playback/`, TTL + capacity cleanup). The core downloads
  the full `source.stream` body once, probes codec/container, applies faststart
  remux or transcoding only when needed, and serves Range/Seek itself. Ordinary
  playback does not add the track to the library or write library files.
- Temporary source songs can search lyric candidates on demand
  (`GET /api/v1/songs/{id}/lyrics/candidates`) without being saved to the
  library. Results whose duration differs too much are omitted, timestamped
  lyrics rank before plain text and then by duration proximity, at most 5 full
  candidates are returned, and the client keeps the chosen lyric locally; after
  ingestion the same song uses the normal library lyric flow.
- Tracks are downloaded and persisted into the library when a user favorites or
  adds them to a playlist (or when an administrator downloads explicitly),
  reusing the cached original when present; metadata cleanup runs only after
  the track is stored in the library.
- Playlists, favorites, recent plays, queue state and now-playing reports are
  stored in SQLite.
- `/api/v1/stats` exposes read-only library counts and live now-playing cards
  for dashboards/widgets.

### Audio quality detection

- Every local track stores its content MD5 (`track.file_md5`). New/changed scans
  and replacement uploads compute the md5; unchanged content never re-triggers
  detection even when metadata changes.
- A lossless file can only be labeled fake when its bitrate is at least half of
  uncompressed PCM; low-bitrate FLAC with an early rolloff is only marked
  suspicious, never fake.
- Releases from `<= 1995` (old recordings) with natural high-frequency rolloff
  are only marked suspicious with reason code `old_recording_rolloff`, never
  fake lossless/fake bitrate.
- A persistent `audio_quality` queue analyzes tracks in the background with
  FFmpeg PCM decoding + FFT spectral metrics (cutoff frequency, high-frequency
  energy, upsampled Hi-Res and padded bit depth checks). New tracks and tracks
  whose md5 changes enter at high priority; existing tracks seed a backlog.
- Detection is **disabled by default** and is enabled/disabled by the administrator
  from the toggle in the Songs admin page (`PUT /api/admin/library/quality/settings`).
  Concurrency is configurable via `[AudioQuality] Workers` (default `4`, max `16`).
- The Songs admin page shows the enable switch and a read-only quality queue
  progress card (counts and current track, no manual queue controls), displays
  one quality label per song, and lets administrators filter songs by quality
  label. User library lists show the same label, and song detail
  (`GET /api/v1/songs/{id}`) returns the full `quality` result including cutoff,
  confidence and `reasons` as stable enum codes (the Web client localizes labels
  and reasons; the API never returns Chinese display text).

### Low-bitrate management

Admin → Content → Low Bitrate lists lossy library tracks below a configurable
threshold (default 320 kbps; adjustable 64–1024 kbps), showing each track's
source, and supports uploading a replacement audio file or deleting a track:

- Besides uploading a file, a library track can be selected as the replacement
  (`POST /api/admin/library/low-bitrate/replace-from-library`): the selected
  track keeps its ID, file and metadata, while playlists, favorites, ratings,
  play history/counts, play queues, now-playing, issue reports and FM cache
  references from the old low-bitrate track are merged onto it and deduplicated;
  the old low-bitrate file, lyric sidecar and transcode/playback/spectrogram
  caches are removed. Old lyrics, offsets, translations and lyric tasks are not
  migrated because the audio timing may no longer match; the selected track
  keeps its own lyrics or is queued for fresh matching when it has none.
- Replacement re-probes the new file and updates bitrate, codec, sample rate,
  bit depth, channels, duration, size, suffix and file path. Title, artist,
  album, album artist, year, genre, track/disc numbers, cover and all other
  library metadata are inherited from the existing row; tags embedded in the
  new file never overwrite them.
- The track ID stays unchanged, so favorites, playlists, play history, lyrics,
  notes, locks and origin references remain attached.
- Old transcodes and temporary plugin playback cache entries for the track are
  cleared automatically, so the next playback uses the replacement file.
- Replacement resets lyric authority: source/ordinary lyrics (from the plugin
  source, the current ordinary lyric or archived ordinary versions) are written
  back as ordinary scraped lyrics; high-precision and manual lyrics, offsets,
  translations, active generation/translation tasks, review issues and lyric
  history are invalidated. High-precision lyrics can then be requested and
  generated again. If no ordinary lyric is available, the track is queued for a
  fresh lyric lookup.
- The uploaded file is validated with ffprobe before the old file is swapped
  and the swap is rolled back if rebuilding the track row fails.
- Deleting a low-bitrate track reuses the library delete flow: the audio file,
  cover sidecars, related playlist/favorite rows and transcode/playback caches
  are removed.
- Admin **Low Bitrate** / **Songs** rows, the user **Library** song table and
  the player secondary menu have a **Spectrum** action that requests
  `GET /api/v1/songs/{id}/spectrogram` as a normal authenticated user (admins use
  the same endpoint). The server renders a cached log-frequency spectrogram PNG
  with ffmpeg, builds a metadata header and places the spectrogram inside a
  rounded framed panel with inner padding; the final PNG also has transparent
  rounded outer corners. The header shows the song title,
  artist, album and rounded cover thumbnail on the left; codec, bit depth,
  sample rate, bitrate and channels on the first center line plus the audio
  quality verdict pill, duration, year and genre on the second line; and the
  Mingyu logo and name on the right. This requires a CJK-capable system font
  (the container installs `font-noto-cjk`; `MINGYU_SPECTROGRAM_FONT` overrides
  the font file; missing cover art or unfinished quality analysis simply omits
  those pieces). The Web UI shows the PNG in a modal with a loading placeholder
  for checking whether a file has real high-frequency content. The cache key
  includes song metadata, cover content hash and quality verdict so changes
  regenerate the image, expires after 24 hours, is capped at 512 MB, and entries
  are removed immediately when the song is replaced or deleted.

## Plugins

### Plugin management

Admin → System → Plugins lists installed plugins with URL, capability tags, URL
patterns, health state and actions: add/edit/delete, manual health check and
open plugin settings page.

- Only the plugin base URL (`http://host:port`, optionally with a path prefix
  such as `https://example.com/mingyu`, but without `/v1`) and optional token are
  entered; the core appends `/v1/...` to that base URL.
- Health is checked at the mandatory fixed endpoint `<base_url>/v1/health`.
- Plugin settings pages are reverse-proxied under `/plugins/<id>/...` after
  admin authentication; the core injects the plugin bearer token and does not
  expose the core session cookie.
- Plugins are unavailable until their health check succeeds; a broken plugin
  never prevents the core from starting.

### Sources

Admin → Sources configures search behavior (`perSource`, ranking mode) and the list
of source plugins:

- Each source can be enabled/disabled, starred as default, and given a proxy.
- Results are returned in the selected order; when the AI model is not
  configured, model ranking automatically falls back to source order.
- Each source can declare `url_patterns`. Pasted URLs are routed to the most
  specific matching plugin (generic `*` patterns are lowest priority), then to
  the configured source order. Direct audio links are handled as direct audio.
- Source plugins that ship lyrics, thumbnails or audio streams (`source.stream`)
  are used through the same plugin protocol. Plugins only return upstream data;
  caching, link metadata cache, format probing, faststart remux/transcoding,
  Range/Seek and cache cleanup are owned by the core.

### Lyrics

Admin → Lyrics is split into secondary tabs:

- **Tracks**: browse/filter tracks, edit lyrics, upload lyric files, manual
  match, batch play.
- **Sources & Settings**: automatic translation switch; drag-sortable
  lyric source priority (enabled sources first with fixed outside numbering,
  disabled sources below and excluded from ordering); cooldown notices.
- **Backfill Tasks**: start backfill, refill timestamps, progress counters, and match
  history.
- **High-precision lyrics**: high-precision lyric generation configuration and queue.

Lyrics sources include `lyrics.search` plugins and, when present, the optional
local LRCLIB SQLite dump at `AppDataPath/lrclib.sqlite3` shown as a local
source. The core only reads the user-provided dump file; it does not bundle,
download or redistribute it. Matching, deduplication, translation queues,
versioning, offsets and manual edits remain in the core. Clients can also vote
whether a track is pure music through `PUT /api/v1/songs/{id}/lyrics/instrumental`:
each user sees their own vote, while non-voters follow the strict majority; ties
or missing votes default to non-instrumental. The vote table is the single
source of truth; legacy fixed pure-music lyric rows are migrated into one admin
vote and removed.

### Metadata cleanup

Admin → Metadata uses the configured AI model to clean track titles/artists/albums
and write tags, then queries enabled `metadata.search` plugins in order to fill
album, year and cover artwork.

- Metadata source priority is drag-sortable; disabled sources move below and do
  not participate in ordering.
- If no metadata source is available/enabled, metadata enrichment is skipped
  and model cleanup still works.
- Force-clean previews before writing: `POST /api/admin/ai/clean/track/preview`
  runs model cleanup and queries every enabled metadata source by `id`, returning
  the model result and all matching candidates. Optional `title`, `artist`,
  `album` and `year` fields act as hints. Confirming calls
  `POST /api/admin/ai/clean/track` with the preview `token` and `selection`
  (`-1` for the model result only, `>=0` to choose a candidate), writing tags
  synchronously and bypassing the lock.
- Manual management supports free-text search (title, artist, album, source, ID,
  genre, path, year and more) plus filters for source, status, title, artist,
  album, album artist, genre and year.
- When metadata sources return multiple matches, the admin page selects none by
  default and requires a manual choice before confirmation.
- `metadata.search` results cover `id`, title/artist/album/album artist, year,
  track/disc number, duration, genre, label, `isrc`, `upc`, language, page URL,
  cover and optional lyrics. Search requests carry the local track duration;
  missing fields never overwrite local tags, and local track id, duration and
  audio file data remain authoritative.

### AI model

Admin → Models configures two OpenAI-compatible endpoints:

- **General model**: metadata cleanup, search ranking, private FM recommendations and
  lyric translation.
- **Audio recognition model**: high-precision lyric generation.

Enable/disable switches save immediately; other fields use the save button.
API keys are stored encrypted and never echoed back to the UI.

## Configuration and deployment

- `config.toml` may be empty; `config.example.toml` documents every supported
  field as comments. Defaults: `DataFolder=/data`, `Port=4533`,
  `Auth.Mode=builtin`; `session.key` and `token.key` are generated under
  `AppDataPath` on first start.
- Distribution is split: core binary, separate frontend assets and the optional
  Compose file. Use the supplied compose file to run the binary in a backend-only
  container and host the built `web/dist` with Caddy/nginx; no combined image is
  published.
- Backups: `mingyu.db` (plus WAL/SHM while stopped), `session.key`, `token.key`,
  `config.toml` and the library directory. Daily SQLite snapshots are written to
  `AppDataPath/backups` (`BackupKeep`, default 3).
