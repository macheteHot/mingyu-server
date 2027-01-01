package apiv1

import (
	"bytes"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	lyricsKindMain        = "main"
	lyricsKindTranslation = "translation"
	// Stored LRC has no language metadata. Main layers are reported as
	// undetermined; translation layers are Simplified Chinese because that is
	// what the bilingual translation writer produces and normalizes on write.
	lyricsLangMain        = "und"
	lyricsLangTranslation = "zh-Hans"

	lyricOriginScraped   = "scraped"
	lyricOriginGenerated = "generated"
	lyricOriginManual    = "manual"

	lyricRequestStateNone                  = "none"
	lyricRequestStateSuspectedInstrumental = "suspected_instrumental"
	lyricRequestStateRejectedManual        = "rejected_manual"

	lyricRequestOutcomeRejectedManual        = "rejected_manual"
	lyricRequestOutcomeRefreshRequired       = "refresh_required"
	lyricRequestOutcomeSuspectedInstrumental = "suspected_instrumental"
	lyricRequestOutcomeFailed                = "failed"
)

// lyricsRoutes declares the lyrics endpoints. The GET handler stamps the
// background lyric lookup queue but never triggers high-precision generation;
// clients opt in explicitly through the request endpoint.
func lyricsRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/lyrics",
			Summary:     "All lyric layers for a song",
			Description: "Returns the source lyric layer and, when the requested language differs from the source language and a translation exists, one matching translation layer with line timing and word cue timing. The target language comes from the `lang` query parameter (BCP-47-ish, e.g. zh-Hans, en, ja) or the Accept-Language header, falling back to zh-Hans. When the requested language equals the source language only the source layer is returned with translationState=none and no translation work is queued. Missing translations return the source layer with translationState=pending and create/merge a translation queue task: standard users wait for admin approval unless their account disables lyric approval (`translationRequest.state=waiting_approval`), while admins and approval-free users queue immediately (`queued` or `waiting_model`). Approved tasks are processed by the background translation worker; ready results are returned on the next request. Main layers use lang \"und\"; translation layers use the requested normalized language. offsetMs is the caller's effective offset (their own calibration vote, else the shared consensus); line and cue timestamps stay on the base clock and clients add offsetMs. singers lists performers/groups with id, name and role (lead/other/chorus/harmony); each lyric line with attribution carries singerId and speaker labels are stripped from text and cue text. Real performer names are preserved; generic placeholder labels (Singer A, Chorus, Harmony and legacy Chinese placeholders) return an empty name. Roles are derived from line counts (most lines is lead) with explicit Chorus/Harmony labels keeping their roles; generated solo lyrics without labels fall back to the track artist as lead, while untagged scraped/manual lyrics have singers []. Also reports lyric origin (scraped/generated/manual), source language, authoritative status, version, translation origin, translationState (translated/none/pending) instrumental is true when the caller's effective community vote marks the song as pure music (own vote, otherwise strict majority; ties default to non-instrumental), and the caller's high-precision request state with canRequest. layers is [] when no lyrics exist. Supports ETag and If-None-Match (304); the ETag includes lyric metadata, target language, singer attribution and request state.",
			Tag:         TagLyrics,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongLyrics,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id or virtual online song ref", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "lang", Type: "string", Description: "Target translation language (BCP-47-ish, e.g. zh-Hans, en, ja); falls back to Accept-Language then zh-Hans"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LyricsResponse{}, Description: "Lyric layers and metadata; layers is [] when no lyrics exist"},
				{Status: http.StatusNotModified, Type: nil, Description: "Lyrics unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not load lyrics"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/lyrics/candidates",
			Summary:     "Search lyric candidates for a song",
			Description: "Searches configured lyric providers using the stored metadata of a local or temporary online song, optionally including lyrics shipped by the owning source for a temporary song. Candidates keep their full lyric content, results whose duration differs too much are dropped, candidates from the song's owning source (source.lyrics or the same-id lyric provider) rank first, then timestamped lyrics before plain text and by duration proximity, and at most 5 items are returned. Built-in local LRCLIB results use source lrclib-local, distinct from the lrclib plugin. Nothing is stored, no lyric record or sidecar is written, and the response carries no high-precision request, translation, offset or instrumental-vote state. The client chooses a candidate and may keep the choice locally; temporary songs switch to GET /api/v1/songs/{id}/lyrics after ingestion.",
			Tag:         TagLyrics,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongLyricCandidates,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id, plugin temporary song id (so-p-...), or legacy online source reference", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LyricCandidatesResponse{}, Description: "Duration-compatible lyric candidates, timestamped first then by duration closeness; items is [] when none match"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusTooManyRequests, Type: ErrorResponse{}, Description: "All lyric providers are cooling down; Retry-After is set"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not search lyrics"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Lyrics service unavailable"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/lyrics/request",
			Summary:     "High-precision lyric request progress",
			Description: "Lightweight polling endpoint for a song's high-precision lyric request. Returns the same caller-visible request fields as the lyrics response and song detail (state, canRequest, requestedByMe, message, taskId, issueId), plus progress (current stage, stageDetail, stageUpdatedAt, createdAt, startedAt, attempts) while a generation task is active and pollAfterMs (3000) as a polling hint. It never triggers generation, writes state or exposes requester names, token usage or raw provider errors. Returns state \"none\" when no request is active, 404 for unknown songs and 409 conflict for temporary online songs.",
			Tag:         TagLyrics,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongLyricsRequestProgress,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id or virtual online song ref", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LyricRequestProgressResponse{}, Description: "Request state and active task progress"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "Temporary online songs cannot use the high-precision lyrics request workflow"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not load lyric request"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/songs/{id}/lyrics/request",
			Summary:     "Request high-precision lyrics",
			Description: "Explicitly requests high-precision audio recognition for the song, passing the lyric version the client observed in observedVersion (empty string when no lyrics are shown). The server decides synchronously whether to queue generation, wait for approval, wait for model enablement, merge into an existing task, open or merge a manual-review issue when generated lyrics are requested again, mark suspected instrumental, refresh after a newly generated lyric, or reject the request for authoritative manual lyrics. Accepted responses uniformly return message \"已请求\" without exposing workflow details; internal state remains available in the GET lyrics request metadata for polling. Returns immediately without waiting for model generation. Repeated requests are idempotent; manual lyrics return 409 conflict and never create a task. Temporary online songs are always rejected with 409 conflict and never create a task.",
			Tag:         TagLyrics,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongLyricsRequest,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id or virtual online song ref", Required: true},
			},
			RequestType: LyricRequestRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LyricRequestResponse{}, Description: "Request accepted, merged or resolved by synchronous checks"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Invalid JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "Manual lyrics are authoritative and cannot be reported, or the song is a temporary online track"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Missing observedVersion"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not create lyric request"},
			},
		},
		{
			Method:      http.MethodPut,
			Pattern:     "/api/v1/songs/{id}/lyrics/offset",
			Summary:     "Set the caller's lyric offset",
			Description: "Stores the authenticated user's absolute lyric offset vote in milliseconds and returns their effective offset. Negative values make lyrics appear earlier and positive values later; the allowed range is -60000..60000. Repeated calls update the caller's single vote. The shared offset used by users without a vote is recomputed as the robust median of all votes. Requires an existing synced lyric.",
			Tag:         TagLyrics,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongLyricsOffset,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id or virtual online song ref", Required: true},
			},
			RequestType: LyricOffsetRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LyricOffsetResponse{}, Description: "Caller's effective lyric offset"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Invalid JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song or lyrics not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Missing/invalid offsetMs or unsynced lyrics"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Lyrics service unavailable"},
			},
		},
		{
			Method:      http.MethodPut,
			Pattern:     "/api/v1/songs/{id}/lyrics/instrumental",
			Summary:     "Vote whether a song is pure music",
			Description: "Stores the authenticated user's vote on whether the song is instrumental (pure music) or not. The caller's own vote takes precedence for them; users without a vote follow the strict majority of all votes, with ties or no votes defaulting to non-instrumental. Repeated calls replace the caller's single vote. Works without existing lyrics.",
			Tag:         TagLyrics,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongLyricsInstrumentalVote,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id or downloaded virtual online ref", Required: true},
			},
			RequestType: LyricInstrumentalRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LyricInstrumentalResponse{}, Description: "Caller's stored instrumental vote"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Invalid JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Missing or invalid instrumental value"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Lyrics service unavailable"},
			},
		},
	}
}

func (s *Server) handleSongLyrics(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	track, ok := s.resolveTrack(ctx, r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}

	var (
		stored *store.Lyric
		err    error
	)
	if s.lyrics != nil {
		// A client asking for lyrics is a strong lookup priority signal. Errors
		// are ignored so an unavailable queue never blocks serving cached lyrics.
		_ = s.lyrics.Request(ctx, track.ID)
		stored, err = s.lyrics.Get(ctx, track.ID)
	} else if s.store != nil {
		stored, err = s.store.Lyric(ctx, track.ID)
	}
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 lyrics read", "track", track.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load lyrics", nil)
		return
	}

	effectiveInstrumental := false
	if s.lyrics != nil {
		if value, voteErr := s.lyrics.EffectiveInstrumentalFor(ctx, track.ID, user.ID); voteErr == nil {
			effectiveInstrumental = value
		} else if s.log != nil {
			s.log.Warn("apiv1 effective instrumental", "track", track.ID, "user", user.ID, "err", voteErr)
		}
	}
	if effectiveInstrumental {
		stored = &store.Lyric{TrackID: track.ID, Source: lyric.SourceInstrumental, Content: lyric.InstrumentalLRC, Synced: true}
	} else if stored != nil && stored.Source == lyric.SourceInstrumental {
		// Legacy pure-music placeholder rows are not real lyrics; the vote table
		// is the only source of truth for instrumental status.
		stored = nil
	}

	var content, wordTiming string
	var offsetMs int64
	if stored != nil {
		content = stored.Content
		wordTiming = stored.WordTiming
		if s.lyrics != nil {
			offsetMs, err = s.lyrics.EffectiveOffsetFor(ctx, stored, user.ID)
			if err != nil {
				if s.log != nil {
					s.log.Warn("apiv1 lyrics offset", "track", track.ID, "user", user.ID, "err", err)
				}
				writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load lyrics", nil)
				return
			}
		} else {
			offsetMs = lyric.OffsetMs(stored.Content)
		}
	}

	hasLyrics := stored != nil && strings.TrimSpace(stored.Content) != ""
	instrumental := effectiveInstrumental
	resp := LyricsResponse{
		SongID:       track.ID,
		Layers:       []LyricLayer{},
		Singers:      []LyricSinger{},
		Instrumental: instrumental,
		Request: LyricRequestInfo{
			State:      lyricRequestStateNone,
			CanRequest: true,
		},
	}
	if hasLyrics {
		targetLang := lyric.NormalizeLanguage(r.URL.Query().Get("lang"))
		if targetLang == "" {
			targetLang = lyric.NegotiateLanguage(r.Header.Get("Accept-Language"), lyric.LangZhHans)
		}
		sourceLang := lyric.NormalizeLanguage(stored.SourceLang)
		mainContent := stored.Content
		legacyTranslation := ""
		legacyLang := ""
		if _, transLines, _ := lyric.SplitLayers(stored.Content); len(transLines) > 0 {
			if mainOnly := strings.TrimSpace(lyric.MainLyrics(stored.Content)); mainOnly != "" {
				mainContent = mainOnly + "\n"
			}
			legacyTranslation = lyric.TranslationLyrics(stored.Content)
			if legacyTranslation != "" {
				legacyLang = lyric.DetectLanguage(legacyTranslation)
			}
		}
		if sourceLang == "" {
			sourceLang = lyric.DetectLanguage(mainContent)
		}
		if sourceLang == "" {
			sourceLang = lyric.LangUnd
		}
		translationContent := ""
		translationLang := targetLang
		translationOrigin := ""
		translationState := "none"
		if !lyric.SameLanguage(sourceLang, targetLang) {
			translationState = "pending"
			if s.store != nil {
				if tr, trErr := s.store.LyricTranslation(ctx, track.ID, targetLang); trErr == nil && tr != nil &&
					tr.State == store.LyricTranslationReady && strings.TrimSpace(tr.Content) != "" &&
					(tr.SourceVersion == stored.Version || tr.SourceVersion == "") {
					translationContent = tr.Content
					translationOrigin = tr.Origin
				}
			}
			if translationContent == "" && legacyTranslation != "" &&
				(lyric.SameLanguage(legacyLang, targetLang) || targetLang == lyric.LangZhHans) {
				translationContent = legacyTranslation
				translationOrigin = stored.TranslationOrigin
			}
			if translationContent != "" {
				translationState = "translated"
				if translationOrigin == "" {
					translationOrigin = stored.Origin
				}
			} else if s.store != nil {
				outcome, reqErr := s.store.RequestLyricTranslation(ctx, user.ID, track.ID, targetLang, stored.Version)
				if reqErr != nil {
					if s.log != nil {
						s.log.Warn("apiv1 request lyric translation", "track", track.ID, "lang", targetLang, "err", reqErr)
					}
				} else {
					reqInfo := LyricRequestInfo{
						State:         outcome.State,
						CanRequest:    outcome.State != "rejected" && outcome.State != "completed",
						RequestedByMe: true,
						Message:       outcome.Message,
						TaskID:        outcome.TaskID,
					}
					resp.TranslationRequest = &reqInfo
				}
			}
		}
		resp.Lang = targetLang
		resp.SourceLang = sourceLang
		resp.Layers, resp.Singers = lyricsBuildLayers(track, stored, mainContent, translationContent, translationLang, offsetMs)
		resp.Origin = stored.Origin
		resp.Authoritative = stored.Origin == lyricOriginManual
		resp.Version = stored.Version
		resp.TranslationOrigin = translationOrigin
		resp.TranslationState = translationState
	}

	if s.store != nil {
		outcome, requestedByMe, snapErr := s.store.LyricRequestSnapshot(ctx, track.ID, user.ID)
		if snapErr != nil {
			if s.log != nil {
				s.log.Warn("apiv1 lyrics request snapshot", "track", track.ID, "user", user.ID, "err", snapErr)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load lyrics", nil)
			return
		}
		resp.Request = buildLyricRequestInfo(resp.Origin, outcome, requestedByMe)
	}
	if instrumental {
		resp.Request.CanRequest = false
	}

	etag := lyricsETag(track.ID, content, wordTiming, offsetMs, resp)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if lyricsETagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

// handleSongLyricCandidates searches lyric sources for a song without writing
// anything to the library or the lyric tables. Temporary songs have no track
// row, so their metadata comes from plugin_track and the client receives full
// candidates to choose from.
func (s *Server) handleSongLyricCandidates(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	if s.lyrics == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Lyrics service unavailable", nil)
		return
	}
	ctx := r.Context()
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	var (
		songID               = id
		q                    lyric.Query
		originType, originID string
	)
	if t, ok := s.resolveTrack(ctx, id); ok {
		songID = t.ID
		q = s.lyrics.QueryFor(*t)
		// Local tracks already have their stored lyric pipeline; this endpoint
		// only adds the owning-source candidate for temporary songs.
	} else {
		pt, ok := s.lookupPluginTrack(ctx, id)
		if !ok {
			var err error
			pt, err = s.ensurePluginRef(ctx, id)
			if err != nil {
				writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
				return
			}
		}
		songID = pt.ID
		q = lyric.Query{Title: pt.Title, Artist: pt.Artist, Duration: pt.Duration}
		originType, originID = pt.Source, pt.RemoteID
	}

	items := []lyric.Result{}
	if q.Title != "" || q.Artist != "" {
		found, err := s.lyrics.SearchCandidates(ctx, q, originType, originID, lyric.CandidateLimit)
		if err != nil {
			var cooling *lyric.CoolingError
			if errors.As(err, &cooling) {
				secs := int(math.Ceil(time.Until(cooling.Until).Seconds()))
				if secs < 1 {
					secs = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				writeError(w, http.StatusTooManyRequests, CodeRateLimited,
					"Lyrics providers are cooling down, please try again later", nil)
				return
			}
			if s.log != nil {
				s.log.Warn("apiv1 lyric candidates", "song", songID, "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not search lyrics", nil)
			return
		}
		items = found
	}
	resp := LyricCandidatesResponse{SongID: songID, Items: make([]LyricCandidate, 0, len(items))}
	for _, item := range items {
		resp.Items = append(resp.Items, LyricCandidate{
			Source:   item.Source,
			RemoteID: item.RemoteID,
			Title:    item.Title,
			Artist:   item.Artist,
			Album:    item.Album,
			Duration: item.Duration,
			Synced:   item.Synced,
			Exact:    item.Exact,
			Content:  item.Content,
		})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, resp)
}

const lyricRequestPollAfterMs = 3000

func lyricRequestActiveState(state string) bool {
	switch state {
	case "waiting_approval", "queued", "waiting_model", "processing":
		return true
	default:
		return false
	}
}

func buildLyricRequestInfo(origin string, outcome store.LyricRequestOutcome, requestedByMe bool) LyricRequestInfo {
	state := strings.TrimSpace(outcome.State)
	if state == "" {
		state = lyricRequestStateNone
	}
	return LyricRequestInfo{
		State:         state,
		CanRequest:    lyricCanRequest(origin, state),
		RequestedByMe: requestedByMe,
		Message:       outcome.Message,
		TaskID:        outcome.TaskID,
		IssueID:       outcome.IssueID,
	}
}

// rejectTemporaryLyricRequest refuses high-precision lyric requests for
// virtual online tracks that have not been saved to the library yet. The
// client hides the button from Song.temporary, but direct API calls still get
// an explicit conflict instead of creating a task or touching the plugin.
func (s *Server) rejectTemporaryLyricRequest(w http.ResponseWriter, r *http.Request) bool {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return false
	}
	if _, ok := s.resolveTrack(r.Context(), id); ok {
		return false
	}
	if _, ok := s.lookupPluginTrack(r.Context(), id); ok {
		writeError(w, http.StatusConflict, CodeConflict,
			"Temporary songs cannot request high-precision lyrics; save the song to the library first", nil)
		return true
	}
	if s.online == nil || !s.online.Enabled() {
		return false
	}
	prefix, sourceID, ok := s.online.ParseRef(id)
	if !ok || prefix == online.HintPrefix || strings.TrimSpace(sourceID) == "" {
		return false
	}
	if _, found := s.online.SourceName(prefix); !found {
		return false
	}
	writeError(w, http.StatusConflict, CodeConflict,
		"Temporary songs cannot request high-precision lyrics; save the song to the library first", nil)
	return true
}

func (s *Server) handleSongLyricsRequestProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.rejectTemporaryLyricRequest(w, r) {
		return
	}
	track, ok := s.resolveTrack(r.Context(), r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	if s.store == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Lyrics service unavailable", nil)
		return
	}
	outcome, requestedByMe, taskProgress, err := s.store.LyricRequestProgress(r.Context(), track.ID, user.ID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 lyric request progress", "track", track.ID, "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load lyric request", nil)
		return
	}
	resp := LyricRequestProgressResponse{
		LyricRequestInfo: buildLyricRequestInfo("", outcome, requestedByMe),
	}
	if lyricRequestActiveState(resp.State) {
		resp.PollAfterMs = lyricRequestPollAfterMs
	}
	if taskProgress != nil {
		resp.Progress = &LyricRequestProgress{
			Stage:          taskProgress.Stage,
			StageDetail:    taskProgress.StageDetail,
			StageUpdatedAt: taskProgress.StageUpdatedAt,
			CreatedAt:      taskProgress.CreatedAt,
			StartedAt:      taskProgress.StartedAt,
			Attempts:       taskProgress.Attempts,
		}
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSongLyricsRequest(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.rejectTemporaryLyricRequest(w, r) {
		return
	}
	track, ok := s.resolveTrack(r.Context(), r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	var req LyricRequestRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	if req.ObservedVersion == nil {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "observedVersion is required", nil)
		return
	}
	if s.store == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Lyrics service unavailable", nil)
		return
	}
	res, err := s.store.RequestHighPrecisionLyric(r.Context(), user.ID, track.ID, *req.ObservedVersion)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 request high-precision lyrics", "track", track.ID, "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create lyric request", nil)
		return
	}
	if res.Outcome == lyricRequestOutcomeRejectedManual {
		writeError(w, http.StatusConflict, CodeConflict, "Manual lyrics are authoritative; no high-precision request is needed", nil)
		return
	}

	resp := LyricRequestResponse{
		Accepted: true,
		Outcome:  res.Outcome,
		State:    strings.TrimSpace(res.State),
		Version:  res.Version,
		Message:  res.Message,
		TaskID:   res.TaskID,
		IssueID:  res.IssueID,
	}
	if resp.State == "" {
		resp.State = lyricRequestStateNone
	}
	// The client-facing acknowledgement is intentionally uniform: internal
	// approval/model/manual-review details stay in the admin queues and GET
	// state for polling, never in the click response copy.
	resp.Accepted = true
	resp.Message = "已请求"
	resp.CanRequest = lyricCanRequest("", resp.State)
	writeJSON(w, http.StatusOK, resp)
}

// lyricCanRequest reports whether the client should show the request/report
// action. Authoritative manual lyrics are never reportable; suspected
// instrumental songs skip generation; every other state allows repeating the
// request so active tasks merge and generated-lyric reports merge into the
// same manual-review issue.
func lyricCanRequest(origin, state string) bool {
	if origin == lyricOriginManual {
		return false
	}
	switch state {
	case lyricRequestStateSuspectedInstrumental, lyricRequestStateRejectedManual:
		return false
	default:
		return true
	}
}

func (s *Server) handleSongLyricsInstrumentalVote(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.lyrics == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Lyrics service unavailable", nil)
		return
	}
	track, ok := s.resolveTrack(r.Context(), r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	var req LyricInstrumentalRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	value, valid := instrumentalVoteValue(req)
	if !valid {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "instrumental is required (true/false)", nil)
		return
	}
	if err := s.lyrics.SetUserInstrumental(r.Context(), track.ID, user.ID, value); err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 set instrumental vote", "track", track.ID, "user", user.ID, "err", err)
		}
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not save instrumental vote", nil)
		return
	}
	writeJSON(w, http.StatusOK, LyricInstrumentalResponse{Instrumental: value})
}

func instrumentalVoteValue(req LyricInstrumentalRequest) (bool, bool) {
	if req.Instrumental != nil {
		return *req.Instrumental, true
	}
	switch strings.ToLower(strings.TrimSpace(req.Decision)) {
	case "instrumental":
		return true, true
	case "not_instrumental", "not-instrumental", "non_instrumental", "non-instrumental":
		return false, true
	}
	return false, false
}

func (s *Server) handleSongLyricsOffset(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.lyrics == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Lyrics service unavailable", nil)
		return
	}
	track, ok := s.resolveTrack(r.Context(), r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	var req LyricOffsetRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	if req.OffsetMs == nil {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "offsetMs is required", nil)
		return
	}
	if *req.OffsetMs < -60000 || *req.OffsetMs > 60000 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "offsetMs must be between -60000 and 60000", nil)
		return
	}
	if _, err := s.lyrics.SetUserOffset(r.Context(), track.ID, user.ID, *req.OffsetMs); err != nil {
		switch {
		case errors.Is(err, lyric.ErrNoLyrics):
			writeError(w, http.StatusNotFound, CodeNotFound, "Lyrics not found", nil)
		case errors.Is(err, lyric.ErrUnsyncedLyrics), errors.Is(err, lyric.ErrOffsetOutOfRange):
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, err.Error(), nil)
		default:
			if s.log != nil {
				s.log.Warn("apiv1 set lyric offset", "track", track.ID, "user", user.ID, "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not save lyric offset", nil)
		}
		return
	}
	writeJSON(w, http.StatusOK, LyricOffsetResponse{OffsetMs: *req.OffsetMs})
}

func lyricsETag(trackID, content, wordTiming string, offsetMs int64, resp LyricsResponse) string {
	data := make([]byte, 0, len(content)+len(wordTiming)+128)
	add := func(s string) {
		data = append(data, s...)
		data = append(data, 0)
	}
	add(content)
	add(wordTiming)
	add(strconv.FormatInt(offsetMs, 10))
	add(resp.Origin)
	add(strconv.FormatBool(resp.Instrumental))
	add(strconv.FormatBool(resp.Authoritative))
	add(resp.Version)
	add(resp.Lang)
	add(resp.SourceLang)
	add(resp.TranslationOrigin)
	add(resp.TranslationState)
	if resp.TranslationRequest != nil {
		add(resp.TranslationRequest.State)
		add(resp.TranslationRequest.Message)
		add(resp.TranslationRequest.TaskID)
		add(strconv.FormatBool(resp.TranslationRequest.RequestedByMe))
	}
	add(resp.Request.State)
	add(strconv.FormatBool(resp.Request.CanRequest))
	add(strconv.FormatBool(resp.Request.RequestedByMe))
	add(resp.Request.Message)
	add(resp.Request.TaskID)
	add(resp.Request.IssueID)
	for _, singer := range resp.Singers {
		add(singer.ID)
		add(singer.Name)
		add(singer.Role)
	}
	for _, layer := range resp.Layers {
		add(layer.Kind)
		add(layer.Lang)
		add(strconv.FormatBool(layer.Synced))
		add(strconv.FormatInt(layer.OffsetMs, 10))
		for _, line := range layer.Lines {
			add(line.SingerID)
			add(line.Text)
			add(strconv.FormatInt(line.StartMs, 10))
			add(strconv.FormatInt(line.EndMs, 10))
		}
	}
	return media.BytesETag("lyrics:"+trackID, data)
}

// lyricsETagMatches performs weak comparison against an If-None-Match header
// value, including "*" and comma-separated tag lists.
func lyricsETagMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	etag = strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == "*" {
			return true
		}
		if strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

func lyricsBuildLayers(track *store.Track, stored *store.Lyric, mainContent, translationContent, translationLang string, offsetMs int64) ([]LyricLayer, []LyricSinger) {
	main, _, synced := lyric.SplitLayers(mainContent)
	if len(main) == 0 {
		// Unparsable single-layer text: keep serving it as plain lyrics.
		main = []lyric.Line{{Value: strings.TrimSpace(mainContent)}}
		synced = false
	} else if track != nil {
		filtered := make([]lyric.Line, 0, len(main))
		for _, line := range main {
			if lyric.IsTrackHeaderLine(line.Value, track.Title, track.ArtistName) {
				continue
			}
			filtered = append(filtered, line)
		}
		if len(filtered) > 0 {
			main = filtered
		}
	}
	var translation []lyric.Line
	if strings.TrimSpace(translationContent) != "" {
		translation, _, _ = lyric.SplitLayers(translationContent)
		if len(translation) == 0 {
			translation = []lyric.Line{{Value: strings.TrimSpace(translationContent)}}
		}
	}
	if translationLang == "" {
		translationLang = lyric.LangZhHans
	}
	plan := lyricsPlanSingers(main, translation, track.ArtistName, stored.Origin == lyricOriginGenerated)
	main, translation = plan.Main, plan.Translation
	durationMs := int64(0)
	if track.Duration > 0 {
		durationMs = int64(math.Round(track.Duration * 1000))
	}

	var wordLines []lyric.WordLine
	if synced && stored.WordTiming != "" {
		wordLines = lyric.DecodeWords(stored.WordTiming)
	}
	cueLines, cueEnds := lyricsCueLines(main, synced, wordLines, plan.MainLabels)

	mainLines := lyricsLines(main, synced, durationMs, cueEnds, plan.MainSingerIDs)
	mainEnds := make(map[int64]int64, len(mainLines))
	for _, line := range mainLines {
		if line.StartMs >= 0 {
			if _, exists := mainEnds[line.StartMs]; !exists {
				mainEnds[line.StartMs] = line.EndMs
			}
		}
	}

	layers := make([]LyricLayer, 0, 2)
	mainLayer := LyricLayer{
		Kind:     lyricsKindMain,
		Lang:     lyricsLangMain,
		Synced:   synced,
		OffsetMs: offsetMs,
		Lines:    mainLines,
		CueLines: cueLines,
	}
	layers = append(layers, mainLayer)

	if len(translation) > 0 {
		layers = append(layers, LyricLayer{
			Kind:     lyricsKindTranslation,
			Lang:     translationLang,
			Synced:   synced,
			OffsetMs: offsetMs,
			Lines:    lyricsLines(translation, synced, durationMs, mainEnds, plan.TransSingerIDs),
		})
	}
	return layers, plan.Singers
}

func lyricsLines(lines []lyric.Line, synced bool, durationMs int64, endsByStart map[int64]int64, singerIDs []string) []LyricLine {
	out := make([]LyricLine, 0, len(lines))
	for i, line := range lines {
		item := LyricLine{Text: line.Value}
		if i < len(singerIDs) {
			item.SingerID = singerIDs[i]
		}
		if synced {
			item.StartMs = line.Start
			end := line.Start
			if i+1 < len(lines) && lines[i+1].Start > line.Start {
				end = lines[i+1].Start
			} else if v, ok := endsByStart[line.Start]; ok && v > end {
				end = v
			} else if durationMs > end {
				end = durationMs
			}
			if end < line.Start {
				end = line.Start
			}
			item.EndMs = end
		}
		out = append(out, item)
	}
	return out
}

// lyricsCueLines maps stored word timing onto the visible main lines by exact
// line start. Lines without word timing (or with text that no longer aligns
// byte-for-byte) simply omit cueLines.
func lyricsCueLines(lines []lyric.Line, synced bool, wordLines []lyric.WordLine, labels []string) ([]LyricCueLine, map[int64]int64) {
	if !synced || len(lines) == 0 || len(wordLines) == 0 {
		return nil, nil
	}
	byStart := make(map[int64]lyric.WordLine, len(wordLines))
	for _, wl := range wordLines {
		if _, exists := byStart[wl.Start]; !exists {
			byStart[wl.Start] = wl
		}
	}
	var out []LyricCueLine
	ends := make(map[int64]int64)
	for i, line := range lines {
		wl, ok := byStart[line.Start]
		if !ok {
			continue
		}
		if i < len(labels) && labels[i] != "" {
			wl.Words = stripWordSpeakerLabel(wl.Words, labels[i])
		}
		cue, ok := lyricsBuildCueLine(i, line, wl)
		if !ok {
			continue
		}
		out = append(out, cue)
		if prev, exists := ends[line.Start]; !exists || cue.EndMs > prev {
			ends[line.Start] = cue.EndMs
		}
	}
	return out, ends
}

func stripWordSpeakerLabel(words []lyric.Word, label string) []lyric.Word {
	if label == "" || len(words) == 0 {
		return words
	}
	out := append([]lyric.Word(nil), words...)
	if strings.HasPrefix(out[0].Text, label) {
		out[0].Text = strings.TrimPrefix(out[0].Text, label)
		if out[0].Text == "" {
			out = out[1:]
		}
	}
	return out
}

func lyricsBuildCueLine(index int, line lyric.Line, wl lyric.WordLine) (LyricCueLine, bool) {
	raw := []byte(line.Value)
	cues := make([]LyricCue, 0, len(wl.Words))
	cursor := 0
	for _, word := range wl.Words {
		if word.Text == "" {
			continue
		}
		at := bytes.Index(raw[cursor:], []byte(word.Text))
		if at < 0 {
			return LyricCueLine{}, false
		}
		start := cursor + at
		end := start + len(word.Text) - 1
		cueEnd := word.End
		if cueEnd < word.Start {
			cueEnd = word.Start
		}
		cues = append(cues, LyricCue{
			StartMs:   word.Start,
			EndMs:     cueEnd,
			Text:      word.Text,
			ByteStart: start,
			ByteEnd:   end,
		})
		cursor = end + 1
	}
	if len(cues) == 0 {
		return LyricCueLine{}, false
	}
	lineEnd := cues[len(cues)-1].EndMs
	if lineEnd < line.Start {
		lineEnd = line.Start
	}
	return LyricCueLine{
		Index:   index,
		StartMs: line.Start,
		EndMs:   lineEnd,
		Text:    line.Value,
		Cues:    cues,
	}, true
}
