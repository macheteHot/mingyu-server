package apiv1

import (
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/spectrogram"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func spectrogramRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/spectrogram",
			Summary:     "Song spectrogram PNG",
			Description: "Returns a log-frequency spectrogram image (PNG by default) for a local library song, generated with ffmpeg and cached by track ID, file mtime, song metadata, cover version and audio quality verdict. The rendered card contains a header with the song title, artist, album and album cover on the left, audio specs plus quality verdict/duration/year/genre in the center, and the Mingyu logo/name on the right; the spectrogram is shown inside a rounded framed panel with inner padding and transparent rounded outer corners when a CJK-capable system font is available (the cover is skipped if missing). Supports global image query parameters width, height and format (jpeg, png, webp, avif). When format is omitted, the Accept header is used as a fallback to choose AVIF or WebP when preferred. Metadata, cover or quality changes invalidate the cached image. Available to any authenticated user (including administrators). The cache expires after 24 hours, is capped at 512 MB, and is cleared when the song is replaced or deleted.",
			Tag:         TagMedia,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongSpectrogram,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Song id (local or virtual online ref with a local library file)", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "v", Type: "string", Description: "Optional cache-busting version (file mtime)"},
				{Name: "width", Type: "integer", Description: "Optional output width in pixels (1-4096; alias w)"},
				{Name: "height", Type: "integer", Description: "Optional output height in pixels (1-4096; alias h)"},
				{Name: "format", Type: "string", Description: "Optional output format: jpeg, jpg, png, webp or avif (alias fmt)", Enum: []string{"jpeg", "jpg", "png", "webp", "avif"}},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, Description: "Spectrogram image (PNG by default; width/height/format may convert it)", MediaTypes: []string{"image/png", "image/jpeg", "image/webp", "image/avif"}},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Missing song id"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song or local file not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not generate spectrogram"},
			},
		},
	}
}

func (s *Server) handleSongSpectrogram(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Song id is required", nil)
		return
	}
	track, found := s.resolveTrack(r.Context(), id)
	if !found || track.FilePath == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	audioPath, err := s.mediaTrackPath(track)
	if err != nil {
		if s.log != nil {
			s.log.Warn("spectrogram track path invalid", "id", track.ID, "err", err)
		}
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	meta := spectrogram.Metadata{
		Title:  track.Title,
		Artist: track.ArtistName,
		Album:  track.AlbumName,
		Audio: spectrogram.AudioInfo{
			Codec:      track.Codec,
			BitDepth:   track.BitDepth,
			SampleRate: track.SampleRate,
			BitRate:    track.BitRate,
			Channels:   track.Channels,
			Duration:   track.Duration,
			Year:       track.Year,
			Genre:      track.Genre,
		},
	}
	if track.HasCover && track.AlbumID != "" && s.coversDir != "" {
		if version := libraryfs.CoverHash(s.coversDir, track.AlbumID); version != "" {
			meta.CoverPath = libraryfs.CoverPath(s.coversDir, track.AlbumID)
			meta.CoverVersion = version
		}
	}
	if s.store != nil {
		if q, err := s.store.AudioQuality(r.Context(), track.ID); err == nil && q != nil && q.Status == store.AudioQualityDone {
			meta.Audio.QualityVerdict = q.Verdict
			meta.Audio.QualityLabel = q.Label
		}
	}
	if err := spectrogram.Serve(w, r, s.cfg.AppDataPath(), track.ID, audioPath, meta); err != nil {
		if spectrogram.IsMissing(err) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song file not found", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("spectrogram failed", "id", track.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not generate spectrogram", nil)
	}
}
