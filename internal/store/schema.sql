-- Schema for Mingyu Server.
-- The full current schema is idempotent and applied on startup.

-- table user
CREATE TABLE IF NOT EXISTS user (
    id            text primary key,
    issuer        text not null default '',
    subject       text not null default '',
    username      text not null unique,
    display_name  text not null default '',
    email         text not null default '',
    is_admin      integer not null default 0,
    created_at    text not null default '',
    last_login_at text not null default ''
, lyric_approval_required integer not null default 1
, ai_recommendation_enabled integer not null default 0
, cache_songs integer not null default 0);

-- table user_token
CREATE TABLE IF NOT EXISTS user_token (
    id           text primary key,
    user_id      text not null references user(id) on delete cascade,
    name         text not null default '',
    prefix       text not null default '',
    token_enc    blob not null,
    token_hash   text not null default '',
    source       text not null default 'manual',
    created_at   text not null default '',
    last_used_at text not null default '',
    last_used_ip text not null default ''
);

-- index user_token_user
CREATE INDEX IF NOT EXISTS user_token_user on user_token (user_id);

-- table playback_events
CREATE TABLE IF NOT EXISTS playback_events (
    user_id    text not null,
    event_id   text not null,
    song_id    text not null,
    completed  integer not null,
    played_at  text not null,
    created_at text not null default '',
    listened_ms integer not null default 0,
    primary key (user_id, event_id)
);

-- index playback_events_user_played_idx
CREATE INDEX IF NOT EXISTS playback_events_user_played_idx
    on playback_events (user_id, played_at desc);

-- index playback_events_user_song_played_idx
CREATE INDEX IF NOT EXISTS playback_events_user_song_played_idx
    on playback_events (user_id, song_id, played_at desc);

-- table app_handoff_code
CREATE TABLE IF NOT EXISTS app_handoff_code (
    code_hash  text primary key,
    user_id    text not null references user(id) on delete cascade,
    name       text not null default '',
    created_at text not null default '',
    expires_at integer not null,
    used_at    text not null default ''
);

-- index app_handoff_code_expires
CREATE INDEX IF NOT EXISTS app_handoff_code_expires on app_handoff_code (expires_at);

-- table auth_invite
CREATE TABLE IF NOT EXISTS auth_invite (
    id         text primary key,
    token_hash text not null unique,
    created_by text not null references user(id) on delete cascade,
    purpose    text not null default 'register',
    is_admin   integer not null default 0,
    expires_at integer not null,
    max_uses   integer not null default 1,
    uses       integer not null default 0,
    revoked_at text not null default '',
    created_at text not null default '',
    used_by    text not null default '',
    used_at    text not null default ''
);

-- index auth_invite_created_by
CREATE INDEX IF NOT EXISTS auth_invite_created_by on auth_invite (created_by);

-- table user_passkey
CREATE TABLE IF NOT EXISTS user_passkey (
    id              text primary key,
    user_id         text not null references user(id) on delete cascade,
    credential_id   text not null unique,
    public_key      blob not null,
    sign_count      integer not null default 0,
    aaguid           text not null default '',
    transports      text not null default '',
    name            text not null default '',
    backup_eligible integer not null default 0,
    backup_state    integer not null default 0,
    created_at      text not null default '',
    last_used_at    text not null default ''
);

-- index user_passkey_user
CREATE INDEX IF NOT EXISTS user_passkey_user on user_passkey (user_id);

-- table user_totp
CREATE TABLE IF NOT EXISTS user_totp (
    user_id        text primary key references user(id) on delete cascade,
    secret_enc     blob not null,
    enabled        integer not null default 0,
    last_used_step integer not null default 0,
    created_at     text not null default '',
    updated_at     text not null default ''
);

-- table user_recovery_code
CREATE TABLE IF NOT EXISTS user_recovery_code (
    id         text primary key,
    user_id    text not null references user(id) on delete cascade,
    code_hash  text not null,
    used_at    text not null default '',
    created_at text not null default ''
);

-- index user_recovery_code_user
CREATE INDEX IF NOT EXISTS user_recovery_code_user on user_recovery_code (user_id);

-- table user_session
CREATE TABLE IF NOT EXISTS user_session (
    id            text primary key,
    user_id       text not null references user(id) on delete cascade,
    token_hash    text not null unique,
    user_agent    text not null default '',
    ip            text not null default '',
    created_at    text not null default '',
    last_seen_at  text not null default '',
    expires_at    integer not null,
    revoked_at    text not null default '',
    needs_rebind  integer not null default 0
);

-- index user_session_user
CREATE INDEX IF NOT EXISTS user_session_user on user_session (user_id);

-- table auth_audit
CREATE TABLE IF NOT EXISTS auth_audit (
    id         text primary key,
    user_id    text not null default '',
    username   text not null default '',
    event      text not null,
    ip         text not null default '',
    user_agent text not null default '',
    detail     text not null default '',
    created_at text not null default ''
);

-- index auth_audit_created_at
CREATE INDEX IF NOT EXISTS auth_audit_created_at on auth_audit (created_at);

-- table fm_mix
CREATE TABLE IF NOT EXISTS fm_mix (
    user_id text primary key references user(id) on delete cascade,
    created text not null, changed text not null, batches text not null,
    discover integer not null default 0
);

-- table fm_log
CREATE TABLE IF NOT EXISTS fm_log (
    user_id text not null references fm_mix(user_id) on delete cascade,
    changed text not null,
    detail text not null,
    primary key(user_id, changed)
);

-- table plugin_track: unified temporary plugin songs (FM, search, radio, etc.)
CREATE TABLE IF NOT EXISTS plugin_track (
    id text primary key, source text not null, remote_id text not null,
    prefix text not null, title text not null, artist text not null, duration integer not null,
    download_state text not null default 'preview',
    download_error text not null default '',
    download_updated_at text not null default '',
    created_at text not null default '',
    updated_at text not null default '',
    unique(source, remote_id)
);
CREATE INDEX IF NOT EXISTS plugin_track_state on plugin_track (download_state);

-- index user_token_hash
CREATE UNIQUE INDEX IF NOT EXISTS user_token_hash on user_token (token_hash) where token_hash <> '';

-- table library
CREATE TABLE IF NOT EXISTS library (
    id         integer primary key autoincrement,
    name       text not null,
    root_path  text not null,
    created_at text not null default ''
);

-- table artist
CREATE TABLE IF NOT EXISTS artist (
    id           text primary key,
    name         text not null,
    alias        text not null default '',
    sort_name    text not null default '',
    cover_art_id text not null default '',
    created_at   text not null default ''
);

-- table artist_profile
CREATE TABLE IF NOT EXISTS artist_profile (
    artist_id text primary key references artist(id) on delete cascade,
    bio text not null default '', aliases text not null default ''
);

-- table artist_cover_attempt
CREATE TABLE IF NOT EXISTS artist_cover_attempt (
    artist_id  text primary key references artist(id) on delete cascade,
    checked_at text not null
);

-- table album
CREATE TABLE IF NOT EXISTS album (
    id           text primary key,
    name         text not null,
    alias        text not null default '',
    artist_id    text not null references artist(id),
    year         integer not null default 0,
    cover_art_id text not null default '',
    cover_kind   text not null default '',
    song_count   integer not null default 0,
    duration     real not null default 0,
    created_at   text not null default ''
);

-- table track
CREATE TABLE IF NOT EXISTS track (
    id             text primary key,
    library_id     integer not null references library(id),
    artist_id      text not null default '',
    artist_credit  text not null default '',
    album_id       text not null default '',
    title          text not null,
    alias          text not null default '',
    sort_title     text not null default '',
    track_no       integer not null default 0,
    disc_no        integer not null default 0,
    year           integer not null default 0,
    genre          text not null default '',
    duration       real not null default 0,
    size           bigint not null default 0,
    file_mtime     integer not null default 0,
    file_md5       text not null default '',
    suffix         text not null default '',
    content_type   text not null default '',
    bit_rate       integer not null default 0,
    bit_depth      integer not null default 0,
    codec          text not null default '',
    sample_rate    integer not null default 0,
    channels       integer not null default 0,
    file_path      text not null default '',
    origin_type    text not null default '',
    origin_id      text not null default '',
    download_state text not null default 'none',
    missing        integer not null default 0,
    locked         integer not null default 0,
    note           text not null default '',
    lyric_state    text not null default 'none',
    lyric_source   text not null default '',
    lyric_local    text not null default '',
    lyric_requested_at text not null default '',
    created_at     text not null default '',
    updated_at     text not null default '',
    check (missing = 0 or file_path <> ''),
    check (download_state in ('none','pending','done','failed')),
    check (lyric_state in ('none','pending','done','missing','failed'))
);

-- index track_local
CREATE UNIQUE INDEX IF NOT EXISTS track_local  on track (library_id, file_path) where file_path <> '';

-- index track_origin
CREATE UNIQUE INDEX IF NOT EXISTS track_origin on track (origin_type, origin_id) where origin_type <> '';

-- Core fields live in track. This row marks database-owned metadata even
-- after unlocking the track for another cleanup pass.
CREATE TABLE IF NOT EXISTS track_metadata (
    track_id text primary key references track(id) on delete cascade,
    label text not null default '',
    isrc text not null default '',
    upc text not null default '',
    language text not null default ''
);

-- table track_artist: ordered artist credits for a track
CREATE TABLE IF NOT EXISTS track_artist (
    track_id  text not null references track(id) on delete cascade,
    artist_id text not null references artist(id) on delete cascade,
    position  integer not null default 0,
    role      text not null default '',
    primary key (track_id, artist_id)
);

-- index track_artist_artist
CREATE INDEX IF NOT EXISTS track_artist_artist on track_artist (artist_id, position);

-- index track_path
CREATE INDEX IF NOT EXISTS track_path on track (library_id, file_path);

-- table audio_quality: background lossless / fake-high-bitrate detection queue + result
CREATE TABLE IF NOT EXISTS audio_quality (
    track_id            text primary key references track(id) on delete cascade,
    status              text not null default 'queued',
    priority            integer not null default 10,
    audio_md5           text not null default '',
    verdict             text not null default '',
    label               text not null default '',
    confidence          real not null default 0,
    cutoff_hz           integer not null default 0,
    nyquist_hz          integer not null default 0,
    sample_rate         integer not null default 0,
    bit_depth           integer not null default 0,
    effective_bit_depth integer not null default 0,
    bit_rate            integer not null default 0,
    codec               text not null default '',
    reasons             text not null default '',
    metrics             text not null default '',
    last_error          text not null default '',
    attempts            integer not null default 0,
    queued_at           text not null default '',
    started_at          text not null default '',
    analyzed_at         text not null default '',
    next_at             text not null default '',
    lease_until         text not null default '',
    updated_at          text not null default ''
);

CREATE INDEX IF NOT EXISTS audio_quality_status on audio_quality (status, priority, queued_at);
CREATE INDEX IF NOT EXISTS audio_quality_verdict on audio_quality (verdict);

-- New tracks with a known md5 enter the quality queue immediately.
CREATE TRIGGER IF NOT EXISTS audio_quality_track_insert
AFTER INSERT ON track
WHEN new.missing = 0 AND new.file_path <> '' AND new.file_md5 <> ''
BEGIN
    INSERT INTO audio_quality (track_id, status, priority, audio_md5, queued_at, updated_at)
    VALUES (new.id, 'queued', 10, new.file_md5, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
    ON CONFLICT(track_id) DO UPDATE SET
        status = 'queued', audio_md5 = excluded.audio_md5, verdict = '', label = '', confidence = 0,
        cutoff_hz = 0, nyquist_hz = 0, sample_rate = 0, bit_depth = 0, effective_bit_depth = 0,
        bit_rate = 0, codec = '', reasons = '', metrics = '', last_error = '', attempts = 0,
        queued_at = excluded.queued_at, started_at = '', analyzed_at = '', next_at = '',
        lease_until = '', updated_at = excluded.updated_at
    WHERE audio_quality.status <> 'running';
END;

-- Changing audio content (md5) queues a fresh analysis; identical files do not.
CREATE TRIGGER IF NOT EXISTS audio_quality_track_md5_update
AFTER UPDATE OF file_md5 ON track
WHEN new.missing = 0 AND new.file_path <> '' AND new.file_md5 <> '' AND new.file_md5 <> old.file_md5
BEGIN
    INSERT INTO audio_quality (track_id, status, priority, audio_md5, queued_at, updated_at)
    VALUES (new.id, 'queued', 10, new.file_md5, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
    ON CONFLICT(track_id) DO UPDATE SET
        priority = 10,
        status = 'queued', audio_md5 = excluded.audio_md5, verdict = '', label = '', confidence = 0,
        cutoff_hz = 0, nyquist_hz = 0, sample_rate = 0, bit_depth = 0, effective_bit_depth = 0,
        bit_rate = 0, codec = '', reasons = '', metrics = '', last_error = '', attempts = 0,
        queued_at = excluded.queued_at, started_at = '', analyzed_at = '', next_at = '',
        lease_until = '', updated_at = excluded.updated_at
    WHERE audio_quality.status <> 'running';
END;

-- index track_album
CREATE INDEX IF NOT EXISTS track_album  on track (album_id);

-- index track_artist_primary
CREATE INDEX IF NOT EXISTS track_artist_primary on track (artist_id);

-- index track_duplicate_match
CREATE INDEX IF NOT EXISTS track_duplicate_match on track(artist_id,lower(sort_title)) where missing=0;

-- index track_title
CREATE INDEX IF NOT EXISTS track_title  on track (sort_title);

-- index track_genre
CREATE INDEX IF NOT EXISTS track_genre on track (genre) where missing = 0 and genre <> '';

-- browse ordering indexes
CREATE INDEX IF NOT EXISTS album_visible_name on album (name collate nocase, id) where song_count > 0;
CREATE INDEX IF NOT EXISTS album_artist_id on album (artist_id) where song_count > 0;
CREATE INDEX IF NOT EXISTS artist_sort_name on artist (sort_name collate nocase, name collate nocase);

-- table lyric
CREATE TABLE IF NOT EXISTS lyric (
    track_id      text primary key references track(id) on delete cascade,
    source        text not null default '',
    remote_id     text not null default '',
    synced        integer not null default 0,
    content       text not null default '',
    translated    integer not null default 0,
    translated_at text not null default '',
    translation_state text not null default '',
    word_timing text not null default '',
    word_checked text not null default '',
    created_at    text not null default '',
    updated_at    text not null default ''
, origin text not null default 'scraped', version text not null default '', translation_origin text not null default '', model text not null default '', manual_by text not null default '', manual_at text not null default '', source_lang text not null default '');

-- index lyric_source
CREATE INDEX IF NOT EXISTS lyric_source on lyric (source);

-- table lyric_offset
CREATE TABLE IF NOT EXISTS lyric_offset (
    track_id   text not null references track(id) on delete cascade,
    user_id    text not null references user(id) on delete cascade,
    offset_ms  integer not null default 0,
    updated_at text not null default '',
    primary key (track_id, user_id)
);

-- index lyric_offset_user
CREATE INDEX IF NOT EXISTS lyric_offset_user on lyric_offset (user_id);

-- table lyric_request
CREATE TABLE IF NOT EXISTS lyric_request (
    track_id text primary key references track(id) on delete cascade,
    requested integer not null,
    previous text not null,
    result text not null default '',
    finished integer not null default 0
);

-- index lyric_request_pending
CREATE INDEX IF NOT EXISTS lyric_request_pending on lyric_request(requested) where finished=0;

-- table playlist
CREATE TABLE IF NOT EXISTS playlist (
    id         text primary key,
    owner_id   text not null references user(id) on delete cascade,
    name       text not null,
    comment    text not null default '',
    public     integer not null default 0,
    created_at text not null default '',
    changed_at text not null default '',
    revision   integer not null default 0
);

-- index playlist_owner_changed
CREATE INDEX IF NOT EXISTS playlist_owner_changed on playlist (owner_id, changed_at desc);

-- table playlist_item
CREATE TABLE IF NOT EXISTS playlist_item (
    id          integer primary key autoincrement,
    playlist_id text not null references playlist(id) on delete cascade,
    track_id    text not null,
    added_at    integer -- UTC Unix microseconds; NULL for undated legacy entries
);

-- index playlist_item_playlist_track
CREATE UNIQUE INDEX IF NOT EXISTS playlist_item_playlist_track on playlist_item (playlist_id, track_id);

-- table smart_playlist
CREATE TABLE IF NOT EXISTS smart_playlist (
    id text primary key,
    owner_id text not null references user(id) on delete cascade,
    name text not null, rules text not null,
    unique(owner_id,name)
);

-- table lyric_match
CREATE TABLE IF NOT EXISTS lyric_match (
    id            integer primary key autoincrement,
    track_id      text not null,
    title         text not null default '',
    artist        text not null default '',
    provider      text not null default '',
    local         integer not null default 0,
    source        text not null default '',
    remote_id     text not null default '',
    result        text not null,
    duration_diff integer not null default 0,
    detail        text not null default '',
    created_at    text not null default ''
);

-- index idx_lyric_match_created
CREATE INDEX IF NOT EXISTS idx_lyric_match_created on lyric_match (created_at desc);

-- index idx_lyric_match_track
CREATE INDEX IF NOT EXISTS idx_lyric_match_track on lyric_match (track_id);

-- table annotation
CREATE TABLE IF NOT EXISTS annotation (
    user_id        text not null references user(id) on delete cascade,
    item_type      text not null,
    item_id        text not null,
    starred_at     text not null default '',
    rating         integer not null default 0,
    play_count     integer not null default 0,
    last_played_at text not null default '',
    primary key (user_id, item_type, item_id)
);

-- index annotation_item
CREATE INDEX IF NOT EXISTS annotation_item on annotation (item_type, item_id);

-- index annotation_starred
CREATE INDEX IF NOT EXISTS annotation_starred on annotation (user_id, item_type, starred_at desc, item_id) where starred_at <> '';

-- table dashboard_plays
CREATE TABLE IF NOT EXISTS dashboard_plays(day text primary key,plays integer not null);

-- index playlist_item_track
CREATE INDEX IF NOT EXISTS playlist_item_track on playlist_item (track_id);

-- table play_queue
CREATE TABLE IF NOT EXISTS play_queue (
    user_id  text not null references user(id) on delete cascade,
    position integer not null,
    track_id text not null,
    primary key (user_id, position)
);

-- table play_queue_state
CREATE TABLE IF NOT EXISTS play_queue_state (
    user_id       text primary key references user(id) on delete cascade,
    current_id    text not null default '',
    current_index integer not null default -1,
    position_ms   integer not null default 0,
    changed_at    text not null default '',
    changed_by    text not null default ''
);

-- table now_playing
CREATE TABLE IF NOT EXISTS now_playing (
    user_id       text not null references user(id) on delete cascade,
    session_id    text not null default 'default',
    media_id      text not null,
    state         text not null default '',
    position_ms   integer not null default 0,
    playback_rate real not null default 1,
    updated_ms    integer not null default 0,
    client        text not null default '',
    primary key (user_id, session_id)
);

-- table scan_state
CREATE TABLE IF NOT EXISTS scan_state (
    library_id    integer primary key references library(id),
    scanning      integer not null default 0,
    scanned_count integer not null default 0,
    last_scan_at  text not null default '',
    last_error    text not null default ''
);

-- table setting
CREATE TABLE IF NOT EXISTS setting (
    key   text primary key,
    value text not null default ''
);

-- table ai_cache
CREATE TABLE IF NOT EXISTS ai_cache (
    video_id   text primary key,
    result     text not null,
    created_at text not null default ''
);

-- table ai_usage
CREATE TABLE IF NOT EXISTS ai_usage (
    day               text primary key,
    requests          integer not null default 0,
    prompt_tokens     integer not null default 0,
    completion_tokens integer not null default 0,
    total_tokens      integer not null default 0
);

-- table source_prefix
CREATE TABLE IF NOT EXISTS source_prefix (
    prefix      text primary key,
    origin_type text not null,
    is_primary  integer not null default 0
);

-- index source_prefix_origin
CREATE INDEX IF NOT EXISTS source_prefix_origin on source_prefix (origin_type);

-- index track_lyric
CREATE INDEX IF NOT EXISTS track_lyric on track (lyric_state);

-- index track_lyric_local
CREATE INDEX IF NOT EXISTS track_lyric_local on track (lyric_local, lyric_state);

-- index lyric_translated
CREATE INDEX IF NOT EXISTS lyric_translated on lyric (translated);

-- index lyric_translation_state
CREATE INDEX IF NOT EXISTS lyric_translation_state on lyric (translation_state);

-- index playlist_item_recent
CREATE INDEX IF NOT EXISTS playlist_item_recent on playlist_item(playlist_id,added_at desc,id desc);

-- table track_fts_key
CREATE TABLE IF NOT EXISTS track_fts_key (
    docid integer primary key,
    track_id text not null unique
);

-- table track_fts
CREATE VIRTUAL TABLE IF NOT EXISTS track_fts using fts5(title, alias, tokenize='trigram', detail=none);

-- table track_fts_content
CREATE TABLE IF NOT EXISTS 'track_fts_content'(id INTEGER PRIMARY KEY, c0, c1);

-- trigger track_fts_insert
CREATE TRIGGER IF NOT EXISTS track_fts_insert after insert on track begin
    insert into track_fts_key(track_id) values(new.id);
    insert into track_fts(rowid, title, alias) values(last_insert_rowid(), new.title, new.alias);
end;

-- trigger track_fts_delete
CREATE TRIGGER IF NOT EXISTS track_fts_delete after delete on track begin
    delete from track_fts where rowid=(select docid from track_fts_key where track_id=old.id);
    delete from track_fts_key where track_id=old.id;
end;

-- trigger track_fts_update
CREATE TRIGGER IF NOT EXISTS track_fts_update after update of id, title, alias on track
when old.id is not new.id or old.title is not new.title or old.alias is not new.alias begin
    update track_fts set title=new.title, alias=new.alias
        where rowid=(select docid from track_fts_key where track_id=old.id);
    update track_fts_key set track_id=new.id where track_id=old.id and old.id<>new.id;
end;

-- table lyric_generation_task
CREATE TABLE IF NOT EXISTS lyric_generation_task (
    id             text primary key,
    track_id       text not null,
    status         text not null,
    base_version   text not null default '',
    result_version text not null default '',
    model          text not null default '',
    prompt_version text not null default '',
    attempts       integer not null default 0,
    next_attempt_at text not null default '',
    lease_until    text not null default '',
    error_code     text not null default '',
    error_detail   text not null default '',
    created_at     text not null default '',
    updated_at     text not null default '',
    started_at     text not null default '',
    finished_at    text not null default ''
, preprocess text not null default '', fallback_reason text not null default '', stage text not null default '', stage_detail text not null default '', stage_updated_at text not null default '', stage_durations text not null default '', prompt_tokens integer not null default 0, completion_tokens integer not null default 0, total_tokens integer not null default 0, translation_ms integer not null default 0);

-- index lyric_generation_task_active
CREATE UNIQUE INDEX IF NOT EXISTS lyric_generation_task_active
    on lyric_generation_task (track_id)
    where status in ('waiting_approval','queued','processing');

-- index lyric_generation_task_status
CREATE INDEX IF NOT EXISTS lyric_generation_task_status
    on lyric_generation_task (status, created_at, id);

-- table lyric_generation_request
CREATE TABLE IF NOT EXISTS lyric_generation_request (
    id               integer primary key autoincrement,
    track_id         text not null,
    user_id          text not null,
    observed_version text not null default '',
    outcome          text not null default '',
    task_id          text not null default '',
    issue_id         text not null default '',
    created_at       text not null default ''
);

-- index lyric_generation_request_track
CREATE INDEX IF NOT EXISTS lyric_generation_request_track on lyric_generation_request (track_id, id desc);

-- index lyric_generation_request_user
CREATE INDEX IF NOT EXISTS lyric_generation_request_user on lyric_generation_request (user_id);

-- index lyric_generation_request_task
CREATE INDEX IF NOT EXISTS lyric_generation_request_task on lyric_generation_request (task_id);

-- index lyric_generation_request_issue
CREATE INDEX IF NOT EXISTS lyric_generation_request_issue on lyric_generation_request (issue_id);

-- index lyric_generation_request_track_user
CREATE INDEX IF NOT EXISTS lyric_generation_request_track_user
    on lyric_generation_request (track_id, user_id, id desc);

-- table lyric_manual_issue
CREATE TABLE IF NOT EXISTS lyric_manual_issue (
    id         text primary key,
    track_id   text not null,
    version    text not null default '',
    status     text not null default 'open',
    first_at   text not null default '',
    last_at    text not null default '',
    updated_at text not null default ''
);

-- index lyric_manual_issue_active
CREATE UNIQUE INDEX IF NOT EXISTS lyric_manual_issue_active
    on lyric_manual_issue (track_id)
    where status in ('open','in_progress');

-- index lyric_manual_issue_status
CREATE INDEX IF NOT EXISTS lyric_manual_issue_status
    on lyric_manual_issue (status, updated_at desc, id);

-- table lyric_manual_report
CREATE TABLE IF NOT EXISTS lyric_manual_report (
    issue_id   text not null,
    user_id    text not null,
    created_at text not null default '',
    primary key (issue_id, user_id)
);

-- table song_issue: client-reported song problems handled from the admin UI
CREATE TABLE IF NOT EXISTS song_issue (
    id         text primary key,
    track_id   text not null references track(id) on delete cascade,
    status     text not null default 'open',
    created_at text not null default '',
    updated_at text not null default ''
);

-- index song_issue_active
CREATE UNIQUE INDEX IF NOT EXISTS song_issue_active
    on song_issue (track_id)
    where status = 'open';

-- index song_issue_status
CREATE INDEX IF NOT EXISTS song_issue_status
    on song_issue (status, updated_at desc, id);

-- table song_issue_report
CREATE TABLE IF NOT EXISTS song_issue_report (
    issue_id   text not null references song_issue(id) on delete cascade,
    user_id    text not null references user(id) on delete cascade,
    note       text not null default '',
    created_at text not null default '',
    updated_at text not null default '',
    primary key (issue_id, user_id)
);

-- table lyric_version_history
CREATE TABLE IF NOT EXISTS lyric_version_history (
    id                 integer primary key autoincrement,
    track_id           text not null,
    version            text not null default '',
    content            text not null default '',
    source             text not null default '',
    origin             text not null default '',
    translation_origin text not null default '',
    synced             integer not null default 0,
    translated         integer not null default 0,
    model              text not null default '',
    manual_by          text not null default '',
    note               text not null default '',
    created_at         text not null default ''
);

-- index lyric_version_history_track
CREATE INDEX IF NOT EXISTS lyric_version_history_track
    on lyric_version_history (track_id, id desc);

-- table lyric_instrumental_override
CREATE TABLE IF NOT EXISTS lyric_instrumental_override (
    track_id   text primary key,
    decision   text not null,
    updated_by text not null default '',
    updated_at text not null default ''
);

-- table lyric_instrumental_vote
CREATE TABLE IF NOT EXISTS lyric_instrumental_vote (
    track_id    text not null references track(id) on delete cascade,
    user_id     text not null references user(id) on delete cascade,
    instrumental integer not null default 0,
    updated_at  text not null default '',
    primary key (track_id, user_id)
);

-- index lyric_instrumental_vote_user
CREATE INDEX IF NOT EXISTS lyric_instrumental_vote_user on lyric_instrumental_vote (user_id);

-- table lyric_generation_usage
CREATE TABLE IF NOT EXISTS lyric_generation_usage (
		day               text primary key,
		requests          integer not null default 0,
		prompt_tokens     integer not null default 0,
		completion_tokens integer not null default 0,
		total_tokens      integer not null default 0
	);

-- table lyric_translation
CREATE TABLE IF NOT EXISTS lyric_translation (
		track_id       text not null references track(id) on delete cascade,
		lang           text not null,
		content        text not null default '',
		state          text not null default 'pending',
		origin         text not null default '',
		model          text not null default '',
		source_version text not null default '',
		error          text not null default '',
		translated_at  text not null default '',
		created_at     text not null default '',
		updated_at     text not null default '',
		primary key (track_id, lang)
	);

-- table lyric_translation_task
CREATE TABLE IF NOT EXISTS lyric_translation_task (
		id             text primary key,
		track_id       text not null references track(id) on delete cascade,
		lang           text not null,
		status         text not null,
		base_version   text not null default '',
		result_version text not null default '',
		model          text not null default '',
		error_code     text not null default '',
		error_detail   text not null default '',
		attempts       integer not null default 0,
		next_attempt_at text not null default '',
		lease_until    text not null default '',
		approved_by    text not null default '',
		rejected_by    text not null default '',
		created_at     text not null default '',
		updated_at     text not null default '',
		started_at     text not null default '',
		finished_at    text not null default ''
	);

-- index lyric_translation_task_active
CREATE UNIQUE INDEX IF NOT EXISTS lyric_translation_task_active
		on lyric_translation_task (track_id, lang)
		where status in ('waiting_approval','queued','processing');

-- index lyric_translation_task_status
CREATE INDEX IF NOT EXISTS lyric_translation_task_status
		on lyric_translation_task (status, created_at, id);

-- table lyric_translation_request
CREATE TABLE IF NOT EXISTS lyric_translation_request (
		id         integer primary key autoincrement,
		task_id    text not null default '',
		track_id   text not null,
		user_id    text not null,
		lang       text not null,
		outcome    text not null default '',
		created_at text not null default ''
	);

-- index lyric_translation_request_task
CREATE INDEX IF NOT EXISTS lyric_translation_request_task
		on lyric_translation_request (task_id, user_id);

-- table state_revision
CREATE TABLE IF NOT EXISTS state_revision (
			id       integer primary key check (id = 1),
			revision integer not null default 0
		);

-- trigger state_revision_library_insert
CREATE TRIGGER IF NOT EXISTS state_revision_library_insert after insert on library begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_library_update
CREATE TRIGGER IF NOT EXISTS state_revision_library_update after update on library begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_library_delete
CREATE TRIGGER IF NOT EXISTS state_revision_library_delete after delete on library begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_scan_state_insert
CREATE TRIGGER IF NOT EXISTS state_revision_scan_state_insert after insert on scan_state begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_scan_state_update
CREATE TRIGGER IF NOT EXISTS state_revision_scan_state_update after update on scan_state begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_scan_state_delete
CREATE TRIGGER IF NOT EXISTS state_revision_scan_state_delete after delete on scan_state begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_artist_insert
CREATE TRIGGER IF NOT EXISTS state_revision_artist_insert after insert on artist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_artist_update
CREATE TRIGGER IF NOT EXISTS state_revision_artist_update after update on artist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_artist_delete
CREATE TRIGGER IF NOT EXISTS state_revision_artist_delete after delete on artist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_album_insert
CREATE TRIGGER IF NOT EXISTS state_revision_album_insert after insert on album begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_album_update
CREATE TRIGGER IF NOT EXISTS state_revision_album_update after update on album begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_album_delete
CREATE TRIGGER IF NOT EXISTS state_revision_album_delete after delete on album begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_track_insert
CREATE TRIGGER IF NOT EXISTS state_revision_track_insert after insert on track begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_track_update
CREATE TRIGGER IF NOT EXISTS state_revision_track_update after update on track begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_track_delete
CREATE TRIGGER IF NOT EXISTS state_revision_track_delete after delete on track begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_annotation_insert
CREATE TRIGGER IF NOT EXISTS state_revision_annotation_insert after insert on annotation begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_annotation_update
CREATE TRIGGER IF NOT EXISTS state_revision_annotation_update after update on annotation begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_annotation_delete
CREATE TRIGGER IF NOT EXISTS state_revision_annotation_delete after delete on annotation begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_playlist_insert
CREATE TRIGGER IF NOT EXISTS state_revision_playlist_insert after insert on playlist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_playlist_update
CREATE TRIGGER IF NOT EXISTS state_revision_playlist_update after update on playlist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_playlist_delete
CREATE TRIGGER IF NOT EXISTS state_revision_playlist_delete after delete on playlist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_playlist_item_insert
CREATE TRIGGER IF NOT EXISTS state_revision_playlist_item_insert after insert on playlist_item begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_playlist_item_update
CREATE TRIGGER IF NOT EXISTS state_revision_playlist_item_update after update on playlist_item begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_playlist_item_delete
CREATE TRIGGER IF NOT EXISTS state_revision_playlist_item_delete after delete on playlist_item begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_smart_playlist_insert
CREATE TRIGGER IF NOT EXISTS state_revision_smart_playlist_insert after insert on smart_playlist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_smart_playlist_update
CREATE TRIGGER IF NOT EXISTS state_revision_smart_playlist_update after update on smart_playlist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- trigger state_revision_smart_playlist_delete
CREATE TRIGGER IF NOT EXISTS state_revision_smart_playlist_delete after delete on smart_playlist begin
					update state_revision set revision = revision + 1 where id = 1;
				end;

-- Initial state revision row used by cache-invalidation triggers.
insert or ignore into state_revision (id, revision) values (1, 0);

-- table cleanup_queue: persistent background metadata cleanup queue
CREATE TABLE IF NOT EXISTS cleanup_queue (
    track_id   text primary key references track(id) on delete cascade,
    priority   integer not null default 20,
    queued_at  text not null default '',
    attempts   integer not null default 0,
    last_error text not null default '',
    next_at    text not null default ''
);

CREATE INDEX IF NOT EXISTS cleanup_queue_order on cleanup_queue (priority, queued_at, track_id);

-- New visible unlocked tracks enter the background cleanup queue immediately.
CREATE TRIGGER IF NOT EXISTS cleanup_queue_track_insert
AFTER INSERT ON track
WHEN new.locked = 0 AND new.missing = 0 AND new.file_path <> ''
BEGIN
    INSERT OR IGNORE INTO cleanup_queue (track_id, priority, queued_at, attempts, last_error, next_at)
    VALUES (new.id, 20, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), 0, '', '');
END;
