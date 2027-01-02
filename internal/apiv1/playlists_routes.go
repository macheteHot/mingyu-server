package apiv1

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// playlistRoutes declares the /api/v1 playlist endpoints.
func playlistRoutes() []RouteSpec {
	playlistIDParam := ParamSpec{Name: "id", Type: "string", Description: "Playlist id", Required: true}
	entryIDParam := ParamSpec{Name: "entryId", Type: "string", Description: "Stable playlist entry id (pli-<n>)", Required: true}
	offsetParam := ParamSpec{Name: "offset", Type: "integer", Description: "Zero-based offset"}
	listLimitParam := ParamSpec{Name: "limit", Type: "integer", Description: "Maximum items to return (default 50, max 200)"}
	entryLimitParam := ParamSpec{Name: "limit", Type: "integer", Description: "Maximum entries to return (default 200, max 1000)"}
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/playlists",
			Summary:     "List playlists",
			Description: "Lists only the caller's own playlists (newest changed first). Other users' playlists are never exposed in v1. Supports ETag and If-None-Match (304). Responses carry ETag, Cache-Control: private, no-cache and Vary: Authorization; matching If-None-Match returns 304 Not Modified with an empty body.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleListPlaylists,
			QueryParams: []ParamSpec{offsetParam, listLimitParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: Paginated[PlaylistSummary]{}, Description: "Paginated playlist summaries"},
				{Status: http.StatusNotModified, Type: nil, Description: "Playlist list unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/playlists",
			Summary:     "Create playlist",
			Description: "Creates a private playlist owned by the caller. songIds may include virtual source ids; storing the playlist triggers their download into the library. Duplicate songIds fail with 409. Unknown ids fail with 422. Returns 201 with Location and ETag headers and the full PlaylistDetail.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleCreatePlaylist,
			RequestType: CreatePlaylistRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusCreated, Type: PlaylistDetail{}, Description: "Playlist created"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "Duplicate song id"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Empty name or unknown song id"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/playlists/{id}",
			Summary:     "Get playlist detail",
			Description: "Returns one of the caller's own PlaylistDetail rows by id with paginated entries and an ETag header (\"pl-<id>-<revision>\"). Requires authentication; foreign playlists are hidden as 404. Supports ETag and If-None-Match (304). Responses carry ETag, Cache-Control: private, no-cache and Vary: Authorization; matching If-None-Match returns 304 Not Modified with an empty body. Missing playlists return 404.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleGetPlaylist,
			PathParams:  []ParamSpec{playlistIDParam},
			QueryParams: []ParamSpec{offsetParam, entryLimitParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaylistDetail{}, Description: "Playlist detail"},
				{Status: http.StatusNotModified, Type: nil, Description: "Playlist unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist not found"},
			},
		},
		{
			Method:      http.MethodPatch,
			Pattern:     "/api/v1/playlists/{id}",
			Summary:     "Update playlist metadata",
			Description: "Updates the name of an owned playlist. Accepts If-Match with the playlist ETag; a stale revision returns 412 with the current etag and revision in error.details. Returns updated PlaylistDetail and new ETag.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleUpdatePlaylist,
			RequestType: UpdatePlaylistRequest{},
			PathParams:  []ParamSpec{playlistIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaylistDetail{}, Description: "Playlist updated"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body or If-Match header"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Not the playlist owner or cross-site request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist not found"},
				{Status: http.StatusPreconditionFailed, Type: ErrorResponse{}, Description: "Stale If-Match revision"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid name or empty update"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/playlists/{id}",
			Summary:     "Delete playlist",
			Description: "Deletes an owned playlist and its entries. Accepts If-Match with the playlist ETag; a stale revision returns 412 with the current etag and revision in error.details.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleDeletePlaylist,
			PathParams:  []ParamSpec{playlistIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Playlist deleted"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed If-Match header"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Not the playlist owner or cross-site request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist not found"},
				{Status: http.StatusPreconditionFailed, Type: ErrorResponse{}, Description: "Stale If-Match revision"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/playlists/{id}/entries",
			Summary:     "Add entries to playlist",
			Description: "Adds songIds at position top (default) or bottom of an owned playlist. Songs already in the playlist and duplicates within songIds fail with 409 without changing the playlist. Local ids are stored directly; virtual source ids are stored and trigger their download into the library. Unknown ids return 422. Accepts If-Match; returns updated full PlaylistDetail and new ETag.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleAddPlaylistEntries,
			RequestType: AddPlaylistEntriesRequest{},
			PathParams:  []ParamSpec{playlistIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaylistDetail{}, Description: "Entries added"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body or If-Match header"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Not the playlist owner or cross-site request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist not found"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "Duplicate song id or song already in playlist"},
				{Status: http.StatusPreconditionFailed, Type: ErrorResponse{}, Description: "Stale If-Match revision"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Empty songIds, unknown song id or invalid position"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/playlists/{id}/entries/{entryId}",
			Summary:     "Remove playlist entry",
			Description: "Removes one entry by stable entry id from an owned playlist. Accepts If-Match; returns updated full PlaylistDetail and new ETag. Missing entry returns 404.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleRemovePlaylistEntry,
			PathParams:  []ParamSpec{playlistIDParam, entryIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaylistDetail{}, Description: "Entry removed"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed entry id or If-Match header"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Not the playlist owner or cross-site request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist or entry not found"},
				{Status: http.StatusPreconditionFailed, Type: ErrorResponse{}, Description: "Stale If-Match revision"},
			},
		},
		{
			Method:      http.MethodPut,
			Pattern:     "/api/v1/playlists/{id}/entries/order",
			Summary:     "Reorder playlist entries",
			Description: "Reorders entries of an owned playlist. entryIds must be a full permutation of the current entry ids; missing, extra or duplicate ids return 422. Accepts If-Match; returns updated full PlaylistDetail and new ETag.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleReorderPlaylistEntries,
			RequestType: ReorderPlaylistEntriesRequest{},
			PathParams:  []ParamSpec{playlistIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaylistDetail{}, Description: "Entries reordered"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body or If-Match header"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Not the playlist owner or cross-site request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist or entry not found"},
				{Status: http.StatusPreconditionFailed, Type: ErrorResponse{}, Description: "Stale If-Match revision"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid entry id or non-permutation order"},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// etagForPlaylist formats the playlist ETag from docs/api-v1.md.
func etagForPlaylist(id string, revision int) string {
	return `"pl-` + id + `-` + strconv.Itoa(revision) + `"`
}

// playlistIfNoneMatch reports whether the request's If-None-Match header
// matches etag (weak comparison, comma-separated lists and "*" supported).
func playlistIfNoneMatch(r *http.Request, etag string) bool {
	return requestIfNoneMatch(r, etag)
}

// parsePlaylistIfMatch parses an optional If-Match header of the form
// "pl-<id>-<revision>" for the given playlist id. It returns nil when no
// precondition was supplied and an error for a malformed header.
func parsePlaylistIfMatch(r *http.Request, playlistID string) (*int, error) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" || raw == "*" {
		return nil, nil
	}
	tag := strings.TrimPrefix(raw, "W/")
	tag = strings.TrimSpace(tag)
	if len(tag) >= 2 && strings.HasPrefix(tag, `"`) && strings.HasSuffix(tag, `"`) {
		tag = tag[1 : len(tag)-1]
	}
	prefix := "pl-" + playlistID + "-"
	if !strings.HasPrefix(tag, prefix) {
		return nil, errors.New("invalid If-Match header")
	}
	rev, err := strconv.Atoi(strings.TrimPrefix(tag, prefix))
	if err != nil || rev < 0 {
		return nil, errors.New("invalid If-Match header")
	}
	return &rev, nil
}

// parsePlaylistEntryID parses "pli-<n>" or a bare numeric entry id.
func parsePlaylistEntryID(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "pli-")
	if s == "" {
		return 0, errors.New("invalid playlist entry id")
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid playlist entry id")
	}
	return id, nil
}

// mapStorePlaylist maps a store playlist row to the v1 summary shape. The
// system flag is false for user playlists; only owned playlists are exposed.
func (s *Server) mapStorePlaylist(p store.Playlist, userID string) PlaylistSummary {
	return PlaylistSummary{
		ID:        p.ID,
		Name:      p.Name,
		Owner:     p.OwnerName,
		OwnerID:   p.OwnerID,
		Readonly:  false,
		System:    false,
		SongCount: p.SongCount,
		Duration:  p.Duration,
		Changed:   p.ChangedAt,
		Revision:  p.Revision,
		CoverArt:  libraryfs.PlaylistCoverID(p.ID),
	}
}

// resolvePlaylistSongIDs resolves each raw id to a canonical local track id or
// keeps a valid virtual source reference so it can be downloaded after the
// playlist mutation. The second result is the offending raw id on failure.
func (s *Server) resolvePlaylistSongIDs(ctx context.Context, rawIDs []string) ([]string, string, bool) {
	resolved := make([]string, 0, len(rawIDs))
	for _, raw := range rawIDs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, raw, false
		}
		if t, ok := s.resolveTrack(ctx, trimmed); ok {
			resolved = append(resolved, t.ID)
			continue
		}
		if pt, ok := s.lookupPluginTrack(ctx, trimmed); ok {
			resolved = append(resolved, pt.ID)
			continue
		}
		if s.validVirtualSongID(ctx, trimmed) {
			resolved = append(resolved, trimmed)
			continue
		}
		return nil, trimmed, false
	}
	return resolved, "", true
}

// buildPlaylistDetail builds a PlaylistDetail for an owned playlist. When
// limit <= 0 every entry is returned; otherwise entries are paginated by
// offset/limit while EntryTotal always reflects the full entry count.
func (s *Server) buildPlaylistDetail(ctx context.Context, userID string, p store.Playlist, offset, limit int) (PlaylistDetail, error) {
	all, err := s.store.PlaylistEntries(ctx, p.ID)
	if err != nil {
		return PlaylistDetail{}, err
	}

	page := all
	if limit > 0 {
		start := offset
		if start < 0 {
			start = 0
		}
		if start > len(all) {
			start = len(all)
		}
		end := start + limit
		if end > len(all) {
			end = len(all)
		}
		page = all[start:end]
	}

	// Load exact local ids in one query, then resolve leftover virtual online
	// refs individually when possible.
	uniqueIDs := make([]string, 0, len(page))
	seenIDs := make(map[string]bool, len(page))
	for _, e := range page {
		if !seenIDs[e.TrackID] {
			seenIDs[e.TrackID] = true
			uniqueIDs = append(uniqueIDs, e.TrackID)
		}
	}
	rawTracks, err := s.store.TracksByIDs(ctx, uniqueIDs)
	if err != nil {
		return PlaylistDetail{}, err
	}
	hiddenLocal := make(map[string]bool)
	localTracks := make(map[string]store.Track, len(rawTracks))
	for id, t := range rawTracks {
		if t.Locked {
			localTracks[id] = t
		} else {
			hiddenLocal[id] = true
		}
	}
	pluginTracks, err := s.store.ListPluginTracks(ctx, uniqueIDs)
	if err != nil {
		return PlaylistDetail{}, err
	}
	for id := range hiddenLocal {
		delete(pluginTracks, id)
	}

	resolvedIDs := make([]string, len(page))
	resolvedPlugins := make([]*store.PluginTrack, len(page))
	tracks := make([]store.Track, 0, len(page))
	pluginList := make([]store.PluginTrack, 0, len(page))
	seenTracks := make(map[string]bool, len(page))
	seenPlugins := make(map[string]bool, len(page))
	addTrack := func(t store.Track) {
		if !seenTracks[t.ID] {
			seenTracks[t.ID] = true
			tracks = append(tracks, t)
		}
	}
	addPlugin := func(pt store.PluginTrack) {
		if !seenPlugins[pt.ID] {
			seenPlugins[pt.ID] = true
			pluginList = append(pluginList, pt)
		}
	}
	for i, e := range page {
		if hiddenLocal[e.TrackID] {
			continue
		}
		if t, ok := localTracks[e.TrackID]; ok {
			resolvedIDs[i] = t.ID
			addTrack(t)
			continue
		}
		if pt, ok := pluginTracks[e.TrackID]; ok {
			resolvedIDs[i] = pt.ID
			rp := pt
			resolvedPlugins[i] = &rp
			addPlugin(pt)
			continue
		}
		if t, ok := s.resolveTrack(ctx, e.TrackID); ok {
			resolvedIDs[i] = t.ID
			addTrack(*t)
			continue
		}
		if pt, ok := s.lookupPluginTrack(ctx, e.TrackID); ok {
			resolvedIDs[i] = pt.ID
			rp := pt
			resolvedPlugins[i] = &rp
			addPlugin(pt)
		}
	}

	songs, err := s.SongList(ctx, userID, tracks)
	if err != nil {
		return PlaylistDetail{}, err
	}
	songByID := make(map[string]Song, len(tracks))
	for i, t := range tracks {
		if i < len(songs) {
			songByID[t.ID] = songs[i]
		}
	}
	pluginSongs, err := s.pluginSongsForUser(ctx, userID, pluginList)
	if err != nil {
		return PlaylistDetail{}, err
	}

	entries := make([]PlaylistEntry, 0, len(page))
	for i, e := range page {
		addedAt := ""
		if e.AddedAt > 0 {
			addedAt = time.UnixMicro(e.AddedAt).UTC().Format(time.RFC3339)
		}
		entry := PlaylistEntry{
			ID:      "pli-" + strconv.FormatInt(e.ID, 10),
			SongID:  e.TrackID,
			AddedAt: addedAt,
		}
		if tid := resolvedIDs[i]; tid != "" {
			if song, ok := songByID[tid]; ok {
				songCopy := song
				entry.Song = &songCopy
			} else if resolvedPlugins[i] != nil {
				if song, ok := pluginSongs[resolvedPlugins[i].ID]; ok {
					songCopy := song
					entry.Song = &songCopy
				}
			}
		}
		entries = append(entries, entry)
	}

	return PlaylistDetail{
		ID:         p.ID,
		Name:       p.Name,
		Owner:      p.OwnerName,
		OwnerID:    p.OwnerID,
		Readonly:   false,
		System:     false,
		SongCount:  p.SongCount,
		Duration:   p.Duration,
		Changed:    p.ChangedAt,
		Revision:   p.Revision,
		CoverArt:   libraryfs.PlaylistCoverID(p.ID),
		EntryTotal: len(all),
		Entries:    entries,
	}, nil
}

// writePlaylistPreconditionFailed writes a 412 with the current playlist etag
// and revision in error.details.
func (s *Server) writePlaylistPreconditionFailed(w http.ResponseWriter, r *http.Request, userID, id string) {
	var details any
	p, err := s.store.OwnedPlaylist(r.Context(), userID, id)
	if err == nil && p != nil {
		details = map[string]any{
			"etag":     etagForPlaylist(p.ID, p.Revision),
			"revision": p.Revision,
		}
	}
	writeError(w, http.StatusPreconditionFailed, CodePreconditionFailed,
		"Playlist revision does not match If-Match", details)
}

// writePlaylistStoreError maps store mutation sentinel errors to v1 responses.
func (s *Server) writePlaylistStoreError(w http.ResponseWriter, r *http.Request, userID, id string, err error, orderMessage string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "Playlist not found", nil)
	case errors.Is(err, store.ErrPlaylistChanged):
		s.writePlaylistPreconditionFailed(w, r, userID, id)
	case errors.Is(err, store.ErrPlaylistEntryNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "Playlist entry not found", nil)
	case errors.Is(err, store.ErrPlaylistDuplicate):
		var dup *store.PlaylistDuplicateError
		details := any(nil)
		if errors.As(err, &dup) {
			details = map[string]any{"songId": dup.SongID}
		}
		writeError(w, http.StatusConflict, CodeConflict, "Song is already in the playlist or duplicated", details)
	case errors.Is(err, store.ErrPlaylistOrder):
		if orderMessage == "" {
			orderMessage = "Invalid playlist ordering"
		}
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, orderMessage, nil)
	default:
		if s.log != nil {
			s.log.Warn("apiv1 playlist mutation", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not update playlist", nil)
	}
}

// reloadAndWritePlaylistDetail reloads the playlist after a mutation and writes
// the full PlaylistDetail with a fresh ETag.
func (s *Server) reloadAndWritePlaylistDetail(w http.ResponseWriter, r *http.Request, userID, id string) {
	ctx := r.Context()
	p, err := s.store.OwnedPlaylist(ctx, userID, id)
	if err != nil || p == nil {
		if s.log != nil && err != nil {
			s.log.Warn("apiv1 reload playlist", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read playlist", nil)
		return
	}
	detail, err := s.buildPlaylistDetail(ctx, userID, *p, 0, 0)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 build playlist detail", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read playlist", nil)
		return
	}
	w.Header().Set("ETag", etagForPlaylist(detail.ID, detail.Revision))
	writeJSON(w, http.StatusOK, detail)
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (s *Server) handleListPlaylists(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	list, err := s.store.OwnedPlaylists(ctx, user.ID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 list playlists", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not list playlists", nil)
		return
	}
	offset, limit := pagination(r, 50, 200)
	total := len(list)
	start := offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	items := make([]PlaylistSummary, 0, end-start)
	for _, p := range list[start:end] {
		items = append(items, s.mapStorePlaylist(p, user.ID))
	}
	writeConditionalJSON(w, r, http.StatusOK, Paginated[PlaylistSummary]{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	}, "playlists", user.ID)
}

func (s *Server) handleGetPlaylist(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	p, err := s.store.OwnedPlaylist(ctx, user.ID, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Playlist not found", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 get playlist", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read playlist", nil)
		return
	}
	if p == nil {
		writeError(w, http.StatusNotFound, CodeNotFound, "Playlist not found", nil)
		return
	}
	etag := etagForPlaylist(p.ID, p.Revision)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Vary", "Authorization")
	if playlistIfNoneMatch(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	offset, limit := pagination(r, 200, 1000)
	detail, err := s.buildPlaylistDetail(ctx, user.ID, *p, offset, limit)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 build playlist detail", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read playlist", nil)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req CreatePlaylistRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Playlist name is required", nil)
		return
	}
	ctx := r.Context()
	songIDs, badID, resolved := s.resolvePlaylistSongIDs(ctx, req.SongIDs)
	if !resolved {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Unknown song id", map[string]any{"songId": badID})
		return
	}
	p, err := s.store.CreatePlaylistV1(ctx, user.ID, name, false, songIDs)
	if err != nil {
		var dup *store.PlaylistDuplicateError
		if errors.As(err, &dup) {
			writeError(w, http.StatusConflict, CodeConflict, "Duplicate song id", map[string]any{"songId": dup.SongID})
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 create playlist", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create playlist", nil)
		return
	}
	if s.online != nil {
		s.online.SavePlaylistTracks(context.WithoutCancel(ctx), user.ID, songIDs)
	}
	detail, err := s.buildPlaylistDetail(ctx, user.ID, *p, 0, 0)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 build playlist detail", "id", p.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read playlist", nil)
		return
	}
	w.Header().Set("Location", "/api/v1/playlists/"+detail.ID)
	w.Header().Set("ETag", etagForPlaylist(detail.ID, detail.Revision))
	writeJSON(w, http.StatusCreated, detail)
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	expectedRev, err := parsePlaylistIfMatch(r, id)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid If-Match header", nil)
		return
	}
	var req UpdatePlaylistRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	var namePtr *string
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Playlist name is required", nil)
			return
		}
		namePtr = &trimmed
	}
	if namePtr == nil {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Playlist name is required", nil)
		return
	}
	if err := s.store.UpdatePlaylistV1(r.Context(), user.ID, id, namePtr, nil, expectedRev); err != nil {
		s.writePlaylistStoreError(w, r, user.ID, id, err, "")
		return
	}
	s.reloadAndWritePlaylistDetail(w, r, user.ID, id)
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	expectedRev, err := parsePlaylistIfMatch(r, id)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid If-Match header", nil)
		return
	}
	if err := s.store.DeletePlaylistV1(r.Context(), user.ID, id, expectedRev); err != nil {
		s.writePlaylistStoreError(w, r, user.ID, id, err, "")
		return
	}
	if s.coversDir != "" {
		_ = os.Remove(libraryfs.PlaylistCoverPath(s.coversDir, id))
		_ = os.Remove(filepath.Join(s.coversDir, libraryfs.PlaylistCoverID(id)+".grid.jpg"))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddPlaylistEntries(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	expectedRev, err := parsePlaylistIfMatch(r, id)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid If-Match header", nil)
		return
	}
	var req AddPlaylistEntriesRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	if req.Position != "" && req.Position != "top" && req.Position != "bottom" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"position must be top or bottom", nil)
		return
	}
	if len(req.SongIDs) == 0 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "songIds is required", nil)
		return
	}
	ctx := r.Context()
	songIDs, badID, resolved := s.resolvePlaylistSongIDs(ctx, req.SongIDs)
	if !resolved {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Unknown song id", map[string]any{"songId": badID})
		return
	}
	if err := s.store.AddPlaylistEntries(ctx, user.ID, id, songIDs, req.Position, expectedRev); err != nil {
		s.writePlaylistStoreError(w, r, user.ID, id, err, "position must be top or bottom")
		return
	}
	if s.online != nil {
		s.online.SavePlaylistTracks(context.WithoutCancel(ctx), user.ID, songIDs)
	}
	s.reloadAndWritePlaylistDetail(w, r, user.ID, id)
}

func (s *Server) handleRemovePlaylistEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	entryID, err := parsePlaylistEntryID(r.PathValue("entryId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid playlist entry id", nil)
		return
	}
	expectedRev, err := parsePlaylistIfMatch(r, id)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid If-Match header", nil)
		return
	}
	if err := s.store.RemovePlaylistEntry(r.Context(), user.ID, id, entryID, expectedRev); err != nil {
		s.writePlaylistStoreError(w, r, user.ID, id, err, "")
		return
	}
	s.reloadAndWritePlaylistDetail(w, r, user.ID, id)
}

func (s *Server) handleReorderPlaylistEntries(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	expectedRev, err := parsePlaylistIfMatch(r, id)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid If-Match header", nil)
		return
	}
	var req ReorderPlaylistEntriesRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	entryIDs := make([]int64, 0, len(req.EntryIDs))
	for _, raw := range req.EntryIDs {
		entryID, err := parsePlaylistEntryID(raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
				"Invalid playlist entry id", map[string]any{"entryId": raw})
			return
		}
		entryIDs = append(entryIDs, entryID)
	}
	if err := s.store.ReorderPlaylistEntries(r.Context(), user.ID, id, entryIDs, expectedRev); err != nil {
		s.writePlaylistStoreError(w, r, user.ID, id, err,
			"entryIds must be a full permutation of the playlist's current entry ids")
		return
	}
	s.reloadAndWritePlaylistDetail(w, r, user.ID, id)
}
