package apiv1

import (
	"context"
	"errors"
	"net/http"

	"github.com/macheteHot/mingyu-server/internal/covergrid"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// tagFM groups the private FM / AI recommendation endpoints in generated docs.
const tagFM = "FM"

// FMSongDTO is one recommended FM song. Local library matches are enriched with
// artist/album/cover ids and source="local" when the track already exists.
type FMSongDTO struct {
	ArtistID      string `json:"artistId,omitempty"`
	AlbumID       string `json:"albumId,omitempty"`
	Album         string `json:"album,omitempty"`
	Cover         string `json:"cover,omitempty"`
	ID            string `json:"id"`
	Title         string `json:"title"`
	Artist        string `json:"artist"`
	Duration      int    `json:"duration"`
	Source        string `json:"source"`
	DownloadState string `json:"downloadState,omitempty"`
}

// FMBatchDTO is one generated recommendation batch.
type FMBatchDTO struct {
	Changed string      `json:"changed"`
	Songs   []FMSongDTO `json:"songs"`
	Note    string      `json:"note"`
	HasLog  bool        `json:"hasLog,omitempty"`
}

// FMRecordingDTO is one reviewed recording candidate for a recommendation match.
type FMRecordingDTO struct {
	Title    string `json:"title"`
	Uploader string `json:"uploader"`
	URL      string `json:"url"`
	Duration int    `json:"duration"`
	Selected bool   `json:"selected"`
}

// FMMatchDTO is one model recommendation match result.
type FMMatchDTO struct {
	Artist      string           `json:"artist"`
	Title       string           `json:"title"`
	Result      string           `json:"result"`
	Source      string           `json:"source,omitempty"`
	LocalTitle  string           `json:"localTitle,omitempty"`
	LocalArtist string           `json:"localArtist,omitempty"`
	Reason      string           `json:"reason,omitempty"`
	Recordings  []FMRecordingDTO `json:"recordings,omitempty"`
}

// FMReviewLogDTO is the model review pass log for ambiguous candidates.
type FMReviewLogDTO struct {
	Model     string `json:"model"`
	System    string `json:"system"`
	Input     string `json:"input"`
	Response  string `json:"response"`
	Error     string `json:"error,omitempty"`
	ElapsedMS int64  `json:"elapsedMs"`
	Tokens    int64  `json:"tokens"`
}

// FMLogDTO is the private recommendation log for one batch.
type FMLogDTO struct {
	Review           *FMReviewLogDTO `json:"review,omitempty"`
	Model            string          `json:"model"`
	System           string          `json:"system"`
	Input            string          `json:"input"`
	Response         string          `json:"response"`
	Profile          string          `json:"profile"`
	Error            string          `json:"error,omitempty"`
	ModelMS          int64           `json:"modelMs"`
	ElapsedMS        int64           `json:"elapsedMs"`
	PromptTokens     int64           `json:"promptTokens"`
	CompletionTokens int64           `json:"completionTokens"`
	TotalTokens      int64           `json:"totalTokens"`
	Matches          []FMMatchDTO    `json:"matches"`
	Filler           int             `json:"filler"`
}

// FMMixResponse is the Web FM polling payload.
type FMMixResponse struct {
	Created                 string          `json:"created"`
	Discover                bool            `json:"discover"`
	AIRecommendationEnabled bool            `json:"aiRecommendationEnabled"`
	CacheSongs              bool            `json:"cacheSongs"`
	Batches                 []FMBatchDTO    `json:"batches"`
	Running                 bool            `json:"running"`
	Starred                 map[string]bool `json:"starred"`
}

// FMActionRequest drives FM refresh/discovery and starring one batch entry.
type FMActionRequest struct {
	Discover *bool  `json:"discover"`
	Refresh  bool   `json:"refresh"`
	ID       string `json:"id"`
	Star     *bool  `json:"star"`
}

// webFMRoutes declares the private FM / AI recommendation endpoints used by the
// Web SPA.
func webFMRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/fm",
			Summary:     "Get private FM recommendation mix",
			Description: "Returns the caller's FM mix with batches, running/starred maps and local-library enrichment; missing local tracks are omitted. With query cover=1 returns the FM JPEG cover image instead (also supports global image query parameters width, height and format; Accept negotiates AVIF/WebP when format is omitted). With query log=<changed> returns that batch's private recommendation log (404 when missing or expired). Responses are private and not cached; POST /api/v1/fm is used for actions.",
			Tag:         tagFM,
			Auth:        AuthUser,
			Handler:     (*Server).handleGetFM,
			QueryParams: []ParamSpec{
				{Name: "cover", Type: "string", Description: "Set to 1 to return the FM JPEG cover image"},
				{Name: "log", Type: "string", Description: "Batch changed timestamp whose private recommendation log to return"},
				{Name: "width", Type: "integer", Description: "Image only (cover=1): optional output width in pixels (1-4096; alias w)"},
				{Name: "height", Type: "integer", Description: "Image only (cover=1): optional output height in pixels (1-4096; alias h)"},
				{Name: "format", Type: "string", Description: "Image only (cover=1): optional output format: jpeg, jpg, png, webp or avif (alias fmt)", Enum: []string{"jpeg", "jpg", "png", "webp", "avif"}},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: FMMixResponse{}, Description: "Private FM mix (or JPEG cover when cover=1, or FMLogDTO when log is set)"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "FM log not found or expired"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not read FM mix, log, annotations or library tracks"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Online FM service unavailable"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/fm",
			Summary:     "Update private FM recommendations",
			Description: "Performs one FM action on the caller's current mix: {id, star} stars/unstars a song id present in the current batches (plugin temporary songs queue a library download on star); {discover} persists the AI discovery preference when the administrator enabled AI recommendations for the caller (403 otherwise) and triggers a refresh; {refresh:true} triggers a refresh. A refresh already running returns 409. Success returns 204.",
			Tag:         tagFM,
			Auth:        AuthUser,
			Handler:     (*Server).handlePostFM,
			RequestType: FMActionRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "FM action applied"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body or invalid/unknown FM operation"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected, or AI recommendations are disabled for the caller"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "FM refresh already running"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "FM action failed (source or disk error)"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Online FM service unavailable"},
			},
		},
	}
}

func (s *Server) fmSongToDTO(t store.FMSong) FMSongDTO {
	return FMSongDTO{
		ArtistID:      t.ArtistID,
		AlbumID:       t.AlbumID,
		Album:         t.Album,
		Cover:         s.coverArtRef(t.Cover),
		ID:            t.ID,
		Title:         t.Title,
		Artist:        t.Artist,
		Duration:      t.Duration,
		Source:        t.Source,
		DownloadState: t.DownloadState,
	}
}

func fmLogToDTO(l store.FMLog) FMLogDTO {
	out := FMLogDTO{
		Model:            l.Model,
		System:           l.System,
		Input:            l.Input,
		Response:         l.Response,
		Profile:          l.Profile,
		Error:            l.Error,
		ModelMS:          l.ModelMS,
		ElapsedMS:        l.ElapsedMS,
		PromptTokens:     l.PromptTokens,
		CompletionTokens: l.CompletionTokens,
		TotalTokens:      l.TotalTokens,
		Matches:          make([]FMMatchDTO, 0, len(l.Matches)),
		Filler:           l.Filler,
	}
	if l.Review != nil {
		out.Review = &FMReviewLogDTO{
			Model:     l.Review.Model,
			System:    l.Review.System,
			Input:     l.Review.Input,
			Response:  l.Review.Response,
			Error:     l.Review.Error,
			ElapsedMS: l.Review.ElapsedMS,
			Tokens:    l.Review.Tokens,
		}
	}
	for _, m := range l.Matches {
		dto := FMMatchDTO{
			Artist:      m.Artist,
			Title:       m.Title,
			Result:      m.Result,
			Source:      m.Source,
			LocalTitle:  m.LocalTitle,
			LocalArtist: m.LocalArtist,
			Reason:      m.Reason,
		}
		if len(m.Recordings) > 0 {
			dto.Recordings = make([]FMRecordingDTO, 0, len(m.Recordings))
			for _, rec := range m.Recordings {
				dto.Recordings = append(dto.Recordings, FMRecordingDTO{
					Title:    rec.Title,
					Uploader: rec.Uploader,
					URL:      rec.URL,
					Duration: rec.Duration,
					Selected: rec.Selected,
				})
			}
		}
		out.Matches = append(out.Matches, dto)
	}
	return out
}

// buildFMMixResponse enriches a stored FM mix with caller annotations and
// local library metadata, omitting local-source entries whose track is gone.
func (s *Server) buildFMMixResponse(ctx context.Context, user *store.User, m store.FMMix, running bool) (FMMixResponse, error) {
	userID := user.ID
	aiAllowed := user.AIRecommendationEnabled
	ids := make([]string, 0)
	known := make(map[string]bool)
	for _, b := range m.Batches {
		for _, t := range b.Songs {
			if !known[t.ID] {
				ids = append(ids, t.ID)
				known[t.ID] = true
			}
		}
	}
	ann, err := s.store.Annotations(ctx, userID, "track", ids)
	if err != nil {
		return FMMixResponse{}, err
	}
	tracks, err := s.store.VisibleTracksByIDs(ctx, ids)
	if err != nil {
		return FMMixResponse{}, err
	}
	starred := make(map[string]bool, len(ids))
	for _, id := range ids {
		starred[id] = ann[id].Starred()
	}
	batches := make([]FMBatchDTO, 0, len(m.Batches))
	for _, b := range m.Batches {
		songs := make([]FMSongDTO, 0, len(b.Songs))
		for _, t := range b.Songs {
			t.DownloadState = ""
			if local, ok := tracks[t.ID]; ok && !local.Missing {
				t.Source = "local"
				t.ArtistID, t.AlbumID, t.Album = local.ArtistID, local.AlbumID, local.AlbumName
				if local.HasCover {
					t.Cover = local.AlbumID
				}
			} else if t.Source == "local" {
				continue
			} else if !s.hiddenLocalTrack(ctx, t.ID) {
				if pt, e := s.store.PluginTrack(ctx, t.ID); e == nil {
					t.DownloadState = s.online.PluginDownloadState(pt)
				}
			} else {
				continue
			}
			songs = append(songs, s.fmSongToDTO(t))
		}
		batches = append(batches, FMBatchDTO{
			Changed: b.Changed,
			Songs:   songs,
			Note:    b.Note,
			HasLog:  b.HasLog,
		})
	}
	return FMMixResponse{
		Created:                 m.Created,
		Discover:                m.Discover && aiAllowed,
		AIRecommendationEnabled: aiAllowed,
		CacheSongs:              user.CacheSongs,
		Batches:                 batches,
		Running:                 running,
		Starred:                 starred,
	}, nil
}

// fmKnownSongIDs collects every song id present in the current FM mix.
func fmKnownSongIDs(m store.FMMix) map[string]bool {
	known := make(map[string]bool)
	for _, b := range m.Batches {
		for _, t := range b.Songs {
			known[t.ID] = true
		}
	}
	return known
}

func (s *Server) handleGetFM(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx, uid := r.Context(), user.ID
	if r.URL.Query().Get("cover") == "1" {
		covergrid.ServeFM(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if changed := r.URL.Query().Get("log"); changed != "" {
		detail, err := s.store.FMLog(ctx, uid, changed)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound,
				"FM recommendation log not found or expired", nil)
			return
		}
		if err != nil {
			if s.log != nil {
				s.log.Warn("apiv1 FM log", "user", uid, "changed", changed, "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError,
				"Could not read FM recommendation log", nil)
			return
		}
		writeJSON(w, http.StatusOK, fmLogToDTO(detail))
		return
	}
	if s.online == nil || s.store == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable,
			"FM service unavailable", nil)
		return
	}
	running := s.online.FMRunning(uid)
	m, err := s.online.FM(ctx, uid)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 FM mix", "user", uid, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError,
			"Could not read FM recommendations", nil)
		return
	}
	resp, err := s.buildFMMixResponse(ctx, user, m, running)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 FM annotations/tracks", "user", uid, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError,
			"Could not read FM annotations or library tracks", nil)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePostFM(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.online == nil || s.store == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable,
			"FM service unavailable", nil)
		return
	}
	ctx, uid := r.Context(), user.ID
	w.Header().Set("Cache-Control", "private, no-store")

	m, err := s.online.FM(ctx, uid)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 FM mix before action", "user", uid, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError,
			"Could not read FM recommendations", nil)
		return
	}
	known := fmKnownSongIDs(m)

	var req FMActionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}

	var actionErr error
	switch {
	case req.Star != nil && known[req.ID]:
		actionErr = s.fmStarTrack(ctx, uid, req.ID, *req.Star)
	case req.Discover != nil || req.Refresh:
		if s.online.FMRunning(uid) {
			writeError(w, http.StatusConflict, CodeConflict,
				"FM recommendations are already updating; try again later", nil)
			return
		}
		if req.Discover != nil {
			if *req.Discover && !user.AIRecommendationEnabled {
				writeError(w, http.StatusForbidden, CodeForbidden,
					"AI recommendations are disabled for this user", nil)
				return
			}
			actionErr = s.store.SetFMDiscovery(ctx, uid, *req.Discover)
		}
		if actionErr == nil {
			s.online.RefreshFM(context.WithoutCancel(ctx), uid)
		}
	default:
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid FM operation", nil)
		return
	}
	if actionErr != nil {
		if s.log != nil {
			s.log.Warn("apiv1 FM action", "user", uid, "err", actionErr)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError,
			"FM operation failed; check sources and disk space", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fmStarTrack stars a song in the current FM batch. Local tracks use the v1
// annotation path; plugin temporary songs queue a library download through the
// shared online.StarTrack path.
func (s *Server) fmStarTrack(ctx context.Context, uid, id string, starred bool) error {
	if _, local := s.resolveTrack(ctx, id); !local {
		_, plugin := s.lookupPluginTrack(ctx, id)
		m := false
		if s.online != nil {
			prefix, _, ok := s.online.ParseRef(id)
			m = ok && prefix != "hint"
		}
		if plugin || m {
			if s.online == nil || !s.online.Enabled() {
				return errors.New("sources are disabled")
			}
			return s.online.StarTrack(ctx, uid, id, starred)
		}
	}
	return s.store.SetStarV1(ctx, uid, "track", id, starred)
}
