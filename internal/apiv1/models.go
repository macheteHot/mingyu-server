package apiv1

import (
	"context"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// Generic list envelopes. Empty collections always encode as [], never null.

type Paginated[T any] struct {
	Items  []T `json:"items"`
	Total  int `json:"total"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

type ItemsTotal[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

type ItemsOnly[T any] struct {
	Items []T `json:"items"`
}

// ---------------------------------------------------------------------------
// Server / auth / user
// ---------------------------------------------------------------------------

type ServerInfo struct {
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	API          APIInfo      `json:"api"`
	Capabilities Capabilities `json:"capabilities"`
	Auth         AuthInfo     `json:"auth"`
	Update       *UpdateInfo  `json:"update,omitempty"`
}

type APIInfo struct {
	Version string `json:"version"`
}

type Capabilities struct {
	Online              bool `json:"online"`
	AI                  bool `json:"ai"`
	AudioRecognition    bool `json:"audioRecognition"`
	HighPrecisionLyrics bool `json:"highPrecisionLyrics"`
	Transcoding         bool `json:"transcoding"`
	ShareResolve        bool `json:"shareResolve"`
	SignedMediaURLs     bool `json:"signedMediaUrls"`
}

type AuthInfo struct {
	Methods             []string `json:"methods"`
	Mode                string   `json:"mode,omitempty"`
	Builtin             bool     `json:"builtin,omitempty"`
	RegistrationEnabled bool     `json:"registrationEnabled,omitempty"`
	InviteRequired      bool     `json:"inviteRequired,omitempty"`
	PasskeyEnabled      bool     `json:"passkeyEnabled,omitempty"`
	TOTPEnabled         bool     `json:"totpEnabled,omitempty"`
	RecoveryEnabled     bool     `json:"recoveryEnabled,omitempty"`
	AppHandoff          bool     `json:"appHandoff,omitempty"`
	DevMode             bool     `json:"devMode"`
	DemoMode            bool     `json:"demoMode,omitempty"`
	LoginURL            string   `json:"loginUrl"`
}

type UserProfile struct {
	ID                      string `json:"id"`
	Username                string `json:"username"`
	DisplayName             string `json:"displayName"`
	Email                   string `json:"email"`
	Admin                   bool   `json:"admin"`
	HasAvatar               bool   `json:"hasAvatar"`
	AvatarVersion           *int64 `json:"avatarVersion"`
	NeedsRebind             bool   `json:"needsRebind"`
	AIRecommendationEnabled bool   `json:"aiRecommendationEnabled"`
	CacheSongs              bool   `json:"cacheSongs"`
}

// UpdatePreferencesRequest updates per-user playback preferences.
type UpdatePreferencesRequest struct {
	CacheSongs *bool `json:"cacheSongs"`
}

type AuthExchangeRequest struct {
	Code         string `json:"code"`
	CodeVerifier string `json:"codeVerifier"`
}

type AuthExchangeResponse struct {
	Token     string  `json:"token"`
	TokenID   string  `json:"tokenId"`
	Username  string  `json:"username"`
	ExpiresAt *string `json:"expiresAt"`
}

// ---------------------------------------------------------------------------
// Library
// ---------------------------------------------------------------------------

// ArtistRef is one ordered artist credit on a song.
type ArtistRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

type Song struct {
	ID              string      `json:"id"`
	Title           string      `json:"title"`
	ArtistID        string      `json:"artistId"`
	Artist          string      `json:"artist"`
	DisplayArtist   string      `json:"displayArtist"`
	Artists         []ArtistRef `json:"artists"`
	AlbumID         string      `json:"albumId"`
	Album           string      `json:"album"`
	AlbumArtist     string      `json:"albumArtist"`
	Track           int         `json:"track"`
	DiscNumber      int         `json:"discNumber"`
	Year            int         `json:"year"`
	Genres          []GenreRef  `json:"genres"`
	CoverArt        string      `json:"coverArt"`
	Duration        float64     `json:"duration"`
	Size            int64       `json:"size"`
	Suffix          string      `json:"suffix"`
	ContentType     string      `json:"contentType"`
	Codec           string      `json:"codec"`
	BitRate         int         `json:"bitRate"`
	SampleRate      int         `json:"sampleRate"`
	BitDepth        *int        `json:"bitDepth"`
	Channels        int         `json:"channels"`
	Source          string      `json:"source"`
	Temporary       bool        `json:"temporary"`
	DownloadState   string      `json:"downloadState,omitempty"`
	Instrumental    bool        `json:"instrumental"`
	Streamable      bool        `json:"streamable"`
	Starred         bool        `json:"starred"`
	StarredAt       *string     `json:"starredAt"`
	PlayCount       int         `json:"playCount"`
	LastPlayedAt    *string     `json:"lastPlayedAt"`
	Created         string      `json:"created"`
	MetadataPending bool        `json:"metadataPending,omitempty"`
	// LyricRequest is only populated by the single-song detail endpoint; list
	// endpoints leave it nil to avoid per-song request lookups.
	LyricRequest *LyricRequestInfo `json:"lyricRequest,omitempty"`
	// Quality is populated by the single-song detail endpoint when audio
	// quality detection has a result or is pending.
	Quality *AudioQualityInfo `json:"quality,omitempty"`
}

// AudioQualityInfo is the audio quality detection result for one song.
type AudioQualityInfo struct {
	Status            string         `json:"status"`
	Verdict           string         `json:"verdict,omitempty"`
	Confidence        float64        `json:"confidence,omitempty"`
	CutoffHz          int            `json:"cutoffHz,omitempty"`
	NyquistHz         int            `json:"nyquistHz,omitempty"`
	SampleRate        int            `json:"sampleRate,omitempty"`
	BitDepth          int            `json:"bitDepth,omitempty"`
	EffectiveBitDepth int            `json:"effectiveBitDepth,omitempty"`
	BitRate           int            `json:"bitRate,omitempty"`
	Codec             string         `json:"codec,omitempty"`
	Reasons           []string       `json:"reasons,omitempty"`
	Metrics           map[string]any `json:"metrics,omitempty"`
	AnalyzedAt        string         `json:"analyzedAt,omitempty"`
	Error             string         `json:"error,omitempty"`
}

type GenreRef struct {
	Name string `json:"name"`
}

type Album struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	SortName      string  `json:"sortName"`
	ArtistID      string  `json:"artistId"`
	Artist        string  `json:"artist"`
	DisplayArtist string  `json:"displayArtist"`
	Year          int     `json:"year"`
	SongCount     int     `json:"songCount"`
	Duration      float64 `json:"duration"`
	Created       string  `json:"created"`
	CoverArt      string  `json:"coverArt"`
	Starred       bool    `json:"starred"`
	StarredAt     *string `json:"starredAt"`
}

type ArtistSummary struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	SortName   string  `json:"sortName"`
	Initial    string  `json:"initial"`
	CoverArt   string  `json:"coverArt"`
	AlbumCount int     `json:"albumCount"`
	SongCount  int     `json:"songCount"`
	Starred    bool    `json:"starred"`
	StarredAt  *string `json:"starredAt"`
}

type ArtistIndex struct {
	Initial string `json:"initial"`
	Count   int    `json:"count"`
}

type ArtistList struct {
	Items  []ArtistSummary `json:"items"`
	Total  int             `json:"total"`
	Offset int             `json:"offset"`
	Limit  int             `json:"limit"`
	Index  []ArtistIndex   `json:"index"`
}

type ArtistDetail struct {
	Artist         ArtistSummary   `json:"artist"`
	Albums         []Album         `json:"albums"`
	TopSongs       []Song          `json:"topSongs"`
	SimilarArtists []ArtistSummary `json:"similarArtists"`
}

type AlbumDetail struct {
	Album Album  `json:"album"`
	Songs []Song `json:"songs"`
}

type Genre struct {
	Name       string `json:"name"`
	SongCount  int    `json:"songCount"`
	AlbumCount int    `json:"albumCount"`
	CoverArt   string `json:"coverArt,omitempty"`
}

// ---------------------------------------------------------------------------
// Playlists
// ---------------------------------------------------------------------------

type PlaylistSummary struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Owner     string  `json:"owner"`
	OwnerID   string  `json:"ownerId"`
	Readonly  bool    `json:"readonly"`
	System    bool    `json:"system"`
	SongCount int     `json:"songCount"`
	Duration  float64 `json:"duration"`
	Changed   string  `json:"changed"`
	Revision  int     `json:"revision"`
	CoverArt  string  `json:"coverArt"`
}

type PlaylistEntry struct {
	ID      string `json:"id"`
	SongID  string `json:"songId"`
	AddedAt string `json:"addedAt"`
	Song    *Song  `json:"song"`
}

type PlaylistDetail struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Owner      string          `json:"owner"`
	OwnerID    string          `json:"ownerId"`
	Readonly   bool            `json:"readonly"`
	System     bool            `json:"system"`
	SongCount  int             `json:"songCount"`
	Duration   float64         `json:"duration"`
	Changed    string          `json:"changed"`
	Revision   int             `json:"revision"`
	CoverArt   string          `json:"coverArt"`
	EntryTotal int             `json:"entryTotal"`
	Entries    []PlaylistEntry `json:"entries"`
}

type CreatePlaylistRequest struct {
	Name    string   `json:"name"`
	SongIDs []string `json:"songIds"`
}

type UpdatePlaylistRequest struct {
	Name *string `json:"name"`
}

type AddPlaylistEntriesRequest struct {
	SongIDs  []string `json:"songIds"`
	Position string   `json:"position"`
}

type ReorderPlaylistEntriesRequest struct {
	EntryIDs []string `json:"entryIds"`
}

// ---------------------------------------------------------------------------
// Favorites
// ---------------------------------------------------------------------------

type FavoriteLists struct {
	Songs   Paginated[Song]          `json:"songs"`
	Albums  Paginated[Album]         `json:"albums"`
	Artists Paginated[ArtistSummary] `json:"artists"`
}

// FavoritesResponse is an alias for FavoriteLists.
type FavoritesResponse = FavoriteLists

// ---------------------------------------------------------------------------
// Search / online / share
// ---------------------------------------------------------------------------

type SearchResultItem struct {
	Kind string `json:"kind"`
	Item any    `json:"item"`
}

type HintItem struct {
	NoticeCode string `json:"noticeCode"`
	Title      string `json:"title"`
	Message    string `json:"message"`
}

type SearchSource struct {
	Name             string  `json:"name"`
	Label            string  `json:"label"`
	Enabled          bool    `json:"enabled"`
	LinkOnly         bool    `json:"linkOnly"`
	RateLimitedUntil *string `json:"rateLimitedUntil"`
	Status           string  `json:"status"`
}

type SearchSourcesResponse struct {
	PreferredSource string         `json:"preferredSource"`
	Sources         []SearchSource `json:"sources"`
	OnlineEnabled   bool           `json:"onlineEnabled"`
	AIEnabled       bool           `json:"aiEnabled"`
	ShareResolve    bool           `json:"shareResolve"`
}

type SearchRequest struct {
	Query  string   `json:"query"`
	Source string   `json:"source"`
	Types  []string `json:"types"`
	Offset int      `json:"offset"`
	Limit  int      `json:"limit"`
}

type SearchResponse struct {
	Items  []SearchResultItem `json:"items"`
	Total  int                `json:"total"`
	Offset int                `json:"offset"`
	Limit  int                `json:"limit"`
}

type ShareResolveRequest struct {
	URL   string `json:"url"`
	Text  string `json:"text"`
	Limit int    `json:"limit"`
}

type ShareResolveResponse struct {
	Kind     string          `json:"kind"`
	Source   string          `json:"source"`
	Title    string          `json:"title"`
	Subtitle string          `json:"subtitle"`
	CoverArt *string         `json:"coverArt"`
	URL      string          `json:"url"`
	Message  string          `json:"message"`
	Songs    []Song          `json:"songs"`
	Albums   []Album         `json:"albums"`
	Artists  []ArtistSummary `json:"artists"`
}

// ---------------------------------------------------------------------------
// Playback / media
// ---------------------------------------------------------------------------

type PlaybackDecision struct {
	SongID      string  `json:"songId"`
	Quality     string  `json:"quality"`
	Mode        string  `json:"mode"`
	Format      *string `json:"format"`
	BitRate     *int    `json:"bitRate"`
	SampleRate  *int    `json:"sampleRate"`
	ContentType *string `json:"contentType"`
	Size        *int64  `json:"size"`
	StreamURL   string  `json:"streamUrl"`
	DownloadURL string  `json:"downloadUrl"`
	ExpiresAt   string  `json:"expiresAt"`
}

type PrewarmRequest struct {
	Quality string `json:"quality"`
}

type PrewarmResponse struct {
	State      string `json:"state"`
	Mode       string `json:"mode"`
	Format     string `json:"format,omitempty"`
	BitRate    int    `json:"bitRate,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
}

type MediaURLRequest struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Quality string `json:"quality"`
	Size    int    `json:"size"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Format  string `json:"format"`
	TTL     int    `json:"ttl"`
}

type MediaURLResponse struct {
	URL       string `json:"url"`
	ExpiresAt string `json:"expiresAt"`
}

type NowPlayingRequest struct {
	SongID      string  `json:"songId"`
	PositionSec float64 `json:"positionSec"`
	IsPlaying   bool    `json:"isPlaying"`
	SessionID   string  `json:"sessionId"`
	Client      string  `json:"client"`
	State       string  `json:"state"`
}

type ScrobbleRequest struct {
	SongID      string  `json:"songId"`
	PlayedAt    string  `json:"playedAt"`
	Completed   bool    `json:"completed"`
	EventID     string  `json:"eventId"`
	ListenedSec float64 `json:"listenedSec"`
}

type ScrobbleResponse struct {
	Accepted  bool `json:"accepted"`
	Duplicate bool `json:"duplicate"`
}

// ---------------------------------------------------------------------------
// Lyrics
// ---------------------------------------------------------------------------

// LyricCandidate is one full lyric result returned by the temporary-song
// candidate search. Results are not persisted; the client chooses one.
type LyricCandidate struct {
	Source   string `json:"source"`
	RemoteID string `json:"remoteId,omitempty"`
	Title    string `json:"title,omitempty"`
	Artist   string `json:"artist,omitempty"`
	Album    string `json:"album,omitempty"`
	Duration int    `json:"duration"`
	Synced   bool   `json:"synced"`
	Exact    bool   `json:"exact"`
	Content  string `json:"content"`
}

// LyricCandidatesResponse is the read-only candidate search response for a
// song. Items is always an array, possibly empty.
type LyricCandidatesResponse struct {
	SongID string           `json:"songId"`
	Items  []LyricCandidate `json:"items"`
}

type LyricsResponse struct {
	SongID             string            `json:"songId"`
	Lang               string            `json:"lang,omitempty"`
	SourceLang         string            `json:"sourceLang,omitempty"`
	Layers             []LyricLayer      `json:"layers"`
	Singers            []LyricSinger     `json:"singers"`
	Origin             string            `json:"origin,omitempty"` // scraped/generated/manual; empty when no lyrics
	Instrumental       bool              `json:"instrumental"`
	Authoritative      bool              `json:"authoritative"`
	Version            string            `json:"version,omitempty"`
	TranslationOrigin  string            `json:"translationOrigin,omitempty"`
	TranslationState   string            `json:"translationState,omitempty"`
	TranslationRequest *LyricRequestInfo `json:"translationRequest,omitempty"`
	Request            LyricRequestInfo  `json:"request"`
}

// LyricSinger describes a performer or vocal group referenced by lyric lines.
// Role is one of lead, other, chorus or harmony. Name is empty for generic
// placeholder labels such as Singer A, Chorus or Harmony.
type LyricSinger struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// LyricRequestInfo reports the caller-visible high-precision lyric request
// state for a song without exposing other users' identity.
type LyricRequestInfo struct {
	State         string `json:"state"`
	CanRequest    bool   `json:"canRequest"`
	RequestedByMe bool   `json:"requestedByMe"`
	Message       string `json:"message,omitempty"`
	TaskID        string `json:"taskId,omitempty"`
	IssueID       string `json:"issueId,omitempty"`
}

// LyricRequestRequest asks the server for high-precision audio recognition or
// reports an error against the observed lyric version. ObservedVersion is
// required and may be an empty string when the client sees no lyrics.
type LyricRequestRequest struct {
	ObservedVersion *string `json:"observedVersion"`
}

// LyricRequestProgress describes the active processing stage of a high-precision
// generation task.
type LyricRequestProgress struct {
	Stage          string `json:"stage,omitempty"`
	StageDetail    string `json:"stageDetail,omitempty"`
	StageUpdatedAt string `json:"stageUpdatedAt,omitempty"`
	CreatedAt      string `json:"createdAt,omitempty"`
	StartedAt      string `json:"startedAt,omitempty"`
	Attempts       int    `json:"attempts,omitempty"`
}

// LyricRequestProgressResponse is the lightweight polling payload for a song's
// high-precision request. It carries the same request fields as the lyrics
// response and song detail plus active-task progress when generation is in
// flight; pollAfterMs is set while the request is active.
type LyricRequestProgressResponse struct {
	LyricRequestInfo
	Progress    *LyricRequestProgress `json:"progress,omitempty"`
	PollAfterMs int                   `json:"pollAfterMs,omitempty"`
}

// LyricRequestResponse is returned immediately after a request is accepted,
// merged or handled by the synchronous pre-checks.
type LyricRequestResponse struct {
	Accepted   bool   `json:"accepted"`
	Outcome    string `json:"outcome"`
	State      string `json:"state"`
	CanRequest bool   `json:"canRequest"`
	Version    string `json:"version,omitempty"`
	Message    string `json:"message,omitempty"`
	TaskID     string `json:"taskId,omitempty"`
	IssueID    string `json:"issueId,omitempty"`
}

// LyricOffsetRequest sets the caller's absolute lyric offset vote. Positive
// values delay lyric lines relative to their stored base timestamps.
type LyricOffsetRequest struct {
	OffsetMs *int64 `json:"offsetMs"`
}

// LyricOffsetResponse reports the caller's stored/effective lyric offset.
type LyricOffsetResponse struct {
	OffsetMs int64 `json:"offsetMs"`
}

// LyricInstrumentalRequest stores the caller's vote on whether a song is pure
// music. Clients should send {"instrumental": true|false}; decision accepts
// "instrumental" or "not_instrumental" as an equivalent form.
type LyricInstrumentalRequest struct {
	Instrumental *bool  `json:"instrumental,omitempty"`
	Decision     string `json:"decision,omitempty"`
}

// LyricInstrumentalResponse reports the value stored by the caller's vote.
type LyricInstrumentalResponse struct {
	Instrumental bool `json:"instrumental"`
}

// SongIssueRequest reports that a local song's metadata and audio do not match.
type SongIssueRequest struct {
	Note string `json:"note,omitempty"`
}

// SongIssueResponse acknowledges a song error report. Repeated reports by the
// same user merge into the existing open issue.
type SongIssueResponse struct {
	Accepted bool `json:"accepted"`
}

type LyricLayer struct {
	Kind     string         `json:"kind"`
	Lang     string         `json:"lang"`
	Synced   bool           `json:"synced"`
	OffsetMs int64          `json:"offsetMs"`
	Lines    []LyricLine    `json:"lines"`
	CueLines []LyricCueLine `json:"cueLines,omitempty"`
}

type LyricLine struct {
	StartMs  int64  `json:"startMs"`
	EndMs    int64  `json:"endMs"`
	Text     string `json:"text"`
	SingerID string `json:"singerId,omitempty"`
}

type LyricCueLine struct {
	Index   int        `json:"index"`
	StartMs int64      `json:"startMs"`
	EndMs   int64      `json:"endMs"`
	Text    string     `json:"text"`
	Cues    []LyricCue `json:"cues"`
}

type LyricCue struct {
	StartMs   int64  `json:"startMs"`
	EndMs     int64  `json:"endMs"`
	Text      string `json:"text"`
	ByteStart int    `json:"byteStart"`
	ByteEnd   int    `json:"byteEnd"`
}

// ---------------------------------------------------------------------------
// DTO mappers
// ---------------------------------------------------------------------------

// SongDTO maps a library track to the v1 Song shape. starredAt is the ISO
// timestamp from the user's annotation, or "" when the track is not starred.
func (s *Server) SongDTO(t store.Track, starredAt string) Song {
	albumArtist := t.AlbumArtistName
	if albumArtist == "" {
		albumArtist = t.ArtistName
	}
	coverArt := ""
	if t.HasCover {
		coverArt = s.coverArtRef(t.AlbumID)
	}
	var bitDepth *int
	if t.BitDepth > 0 {
		v := t.BitDepth
		bitDepth = &v
	}
	genres := make([]GenreRef, 0, 1)
	if t.Genre != "" {
		genres = append(genres, GenreRef{Name: t.Genre})
	}
	playable := t.FilePath != ""
	starred := starredAt != ""
	var starredPtr *string
	if starred {
		v := starredAt
		starredPtr = &v
	}
	return Song{
		ID:              t.ID,
		Title:           t.Title,
		ArtistID:        t.ArtistID,
		Artist:          t.ArtistName,
		DisplayArtist:   t.ArtistName,
		Artists:         artistRefsDTO(t),
		AlbumID:         t.AlbumID,
		Album:           t.AlbumName,
		AlbumArtist:     albumArtist,
		Track:           t.TrackNo,
		DiscNumber:      t.DiscNo,
		Year:            t.Year,
		Genres:          genres,
		CoverArt:        coverArt,
		Duration:        t.Duration,
		Size:            t.Size,
		Suffix:          t.Suffix,
		ContentType:     t.ContentType,
		Codec:           t.Codec,
		BitRate:         t.BitRate,
		SampleRate:      t.SampleRate,
		BitDepth:        bitDepth,
		Channels:        t.Channels,
		Source:          "local",
		Streamable:      playable,
		Starred:         starred,
		StarredAt:       starredPtr,
		PlayCount:       0,
		Created:         t.CreatedAt,
		MetadataPending: !t.Locked,
	}
}

func artistRefsDTO(t store.Track) []ArtistRef {
	if len(t.Artists) > 0 {
		out := make([]ArtistRef, 0, len(t.Artists))
		for _, a := range t.Artists {
			out = append(out, ArtistRef{ID: a.ID, Name: a.Name, Role: a.Role})
		}
		return out
	}
	role := "primary"
	return []ArtistRef{{ID: t.ArtistID, Name: t.ArtistName, Role: role}}
}

// SongList maps a slice of tracks and hydrates starred/playCount annotations
// for userID in one query.
func (s *Server) SongList(ctx context.Context, userID string, tracks []store.Track) ([]Song, error) {
	out := make([]Song, 0, len(tracks))
	if len(tracks) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(tracks))
	for _, t := range tracks {
		ids = append(ids, t.ID)
	}
	ann := map[string]store.Annotation{}
	if userID != "" {
		var err error
		ann, err = s.store.Annotations(ctx, userID, "track", ids)
		if err != nil {
			return nil, err
		}
	}
	for _, t := range tracks {
		a := ann[t.ID]
		dto := s.SongDTO(t, a.StarredAt)
		dto.PlayCount = a.PlayCount
		if a.LastPlayedAt != "" {
			v := a.LastPlayedAt
			dto.LastPlayedAt = &v
		}
		out = append(out, dto)
	}
	if s.lyrics != nil && len(out) > 0 {
		if states, err := s.lyrics.EffectiveInstrumentalMap(ctx, userID, ids); err == nil {
			for i := range out {
				out[i].Instrumental = states[tracks[i].ID]
			}
		}
	}
	return out, nil
}

// AlbumDTO maps a library album to the v1 Album shape.
func (s *Server) AlbumDTO(a store.Album, starredAt string) Album {
	starred := starredAt != ""
	var starredPtr *string
	if starred {
		v := starredAt
		starredPtr = &v
	}
	return Album{
		ID:            a.ID,
		Name:          a.Name,
		SortName:      a.Name,
		ArtistID:      a.ArtistID,
		Artist:        a.ArtistName,
		DisplayArtist: a.ArtistName,
		Year:          a.Year,
		SongCount:     a.SongCount,
		Duration:      a.Duration,
		Created:       a.CreatedAt,
		CoverArt:      s.coverArtRef(a.CoverArtID),
		Starred:       starred,
		StarredAt:     starredPtr,
	}
}

// AlbumList maps a slice of albums and hydrates starred annotations for userID.
func (s *Server) AlbumList(ctx context.Context, userID string, albums []store.Album) ([]Album, error) {
	out := make([]Album, 0, len(albums))
	if len(albums) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(albums))
	for _, a := range albums {
		ids = append(ids, a.ID)
	}
	ann := map[string]store.Annotation{}
	if userID != "" {
		var err error
		ann, err = s.store.Annotations(ctx, userID, "album", ids)
		if err != nil {
			return nil, err
		}
	}
	for _, a := range albums {
		out = append(out, s.AlbumDTO(a, ann[a.ID].StarredAt))
	}
	return out, nil
}

// ArtistSummaryDTO maps an artist with its aggregate counts to the v1 summary.
func (s *Server) ArtistSummaryDTO(a store.Artist, albumCount, songCount int, starredAt string) ArtistSummary {
	starred := starredAt != ""
	var starredPtr *string
	if starred {
		v := starredAt
		starredPtr = &v
	}
	return ArtistSummary{
		ID:         a.ID,
		Name:       a.Name,
		SortName:   a.SortName,
		Initial:    store.ArtistInitial(a.SortName, a.Name),
		CoverArt:   s.coverArtRef(a.CoverArtID),
		AlbumCount: albumCount,
		SongCount:  songCount,
		Starred:    starred,
		StarredAt:  starredPtr,
	}
}

// ArtistSummaryFromStat maps a browse/catalog ArtistStat row.
func (s *Server) ArtistSummaryFromStat(a store.ArtistStat, starredAt string) ArtistSummary {
	return s.ArtistSummaryDTO(a.Artist, a.AlbumCount, a.SongCount, starredAt)
}

// ArtistSummaryList maps ArtistStat rows and hydrates starred annotations.
func (s *Server) ArtistSummaryList(ctx context.Context, userID string, stats []store.ArtistStat) ([]ArtistSummary, error) {
	out := make([]ArtistSummary, 0, len(stats))
	if len(stats) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(stats))
	for _, a := range stats {
		ids = append(ids, a.ID)
	}
	ann := map[string]store.Annotation{}
	if userID != "" {
		var err error
		ann, err = s.store.Annotations(ctx, userID, "artist", ids)
		if err != nil {
			return nil, err
		}
	}
	for _, a := range stats {
		out = append(out, s.ArtistSummaryFromStat(a, ann[a.ID].StarredAt))
	}
	return out, nil
}
