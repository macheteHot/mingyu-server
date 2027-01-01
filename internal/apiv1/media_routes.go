package apiv1

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/covergrid"
	"github.com/macheteHot/mingyu-server/internal/imagetransform"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

// Signed media URL kinds. The same value is used both when minting the URL and
// when verifying it, so a signature for one endpoint can never be replayed on
// another.
const (
	mediaKindStream   = "stream"
	mediaKindDownload = "download"
	mediaKindCover    = "cover"
	mediaKindAvatar   = "avatar"
)

const (
	mediaDefaultPlaybackQuality = "320"
	mediaDefaultDownloadQuality = "original"
)

var (
	mediaCoverIDRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	coverVersionRe  = regexp.MustCompile(`^[0-9a-f]{8,32}$`)
	coverCacheImmut = "public, max-age=31536000, immutable"
)

// validCoverID accepts a bare cover id or one with a content-hash suffix.
func validCoverID(id string) bool {
	base, version := libraryfs.SplitCoverVersion(id)
	if !mediaCoverIDRe.MatchString(base) {
		return false
	}
	if strings.Contains(id, libraryfs.CoverVersionSep) {
		return coverVersionRe.MatchString(version)
	}
	return true
}

var errMediaInvalidPath = errors.New("invalid media path")

func mediaRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/playback",
			Summary:     "Playback decision and signed media URLs",
			Description: "Returns the actual playback decision (direct, transcode or online) and short-lived signed stream/download URLs for a local or virtual online song id.",
			Tag:         TagMedia,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongPlayback,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Song id (local or virtual online ref)", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "quality", Type: "string", Description: "Quality tier: original, 256, 320, 1411, 2304, 4608, 9216 (default 320)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaybackDecision{}, Description: "Playback decision and signed URLs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid quality tier"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/songs/{id}/prewarm",
			Summary:     "Prewarm a transcode cache entry",
			Description: "Starts or reuses a background transcode job without waiting for ffmpeg. The returned state is started, queued, running, cached or skipped. Prewarm requests are low priority behind foreground stream requests and do not record playback activity.",
			Tag:         TagMedia,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongPrewarm,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Song id (local or virtual online ref)", Required: true},
			},
			RequestType: PrewarmRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PrewarmResponse{}, Description: "Prewarm state and output metadata"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Missing song id or malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid quality tier"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Transcoder unavailable"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not start prewarm"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/media-url",
			Summary:     "Mint a signed media URL",
			Description: "Mints a short-lived signed URL for stream, download, cover or avatar media endpoints.",
			Tag:         TagMedia,
			Auth:        AuthUser,
			Handler:     (*Server).handleMediaURL,
			RequestType: MediaURLRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: MediaURLResponse{}, Description: "Signed media URL"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON or missing kind/id"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid kind, id or quality"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/stream",
			Summary:     "Signed/authenticated audio stream",
			Description: "Streams local audio (transcoding through the shared cache when needed) or proxies a virtual online song. Supports Range, HEAD, ETag and X-Mingyu-* output metadata headers.",
			Tag:         TagMedia,
			Auth:        AuthUserOrSigned,
			Handler:     (*Server).handleSongStream,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Song id (local or virtual online ref)", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "quality", Type: "string", Description: "Quality tier: original, 256, 320, 1411, 2304, 4608, 9216 (default 320)"},
				{Name: "uid", Type: "string", Description: "Signed media user id"},
				{Name: "exp", Type: "integer", Description: "Signed media expiry (Unix seconds)"},
				{Name: "sig", Type: "string", Description: "Signed media HMAC signature"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, Description: "Audio stream"},
				{Status: http.StatusPartialContent, Type: nil, Description: "Partial audio stream"},
				{Status: http.StatusNotModified, Type: nil, Description: "Conditional request matched"},
				{Status: http.StatusRequestedRangeNotSatisfiable, Type: nil, Description: "Range not satisfiable (Content-Range: bytes */total)"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication/signature"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song or file not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid quality tier"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Transcode or internal failure"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Transcoder or source unavailable"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/download",
			Summary:     "Signed/authenticated file download",
			Description: "Returns the audio file as an attachment with Content-Disposition, Range support and X-Mingyu-* output metadata headers.",
			Tag:         TagMedia,
			Auth:        AuthUserOrSigned,
			Handler:     (*Server).handleSongDownload,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Song id (local or virtual online ref)", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "quality", Type: "string", Description: "Quality tier: original, 256, 320, 1411, 2304, 4608, 9216 (default original)"},
				{Name: "uid", Type: "string", Description: "Signed media user id"},
				{Name: "exp", Type: "integer", Description: "Signed media expiry (Unix seconds)"},
				{Name: "sig", Type: "string", Description: "Signed media HMAC signature"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, Description: "Audio file attachment"},
				{Status: http.StatusPartialContent, Type: nil, Description: "Partial audio file"},
				{Status: http.StatusNotModified, Type: nil, Description: "Conditional request matched"},
				{Status: http.StatusRequestedRangeNotSatisfiable, Type: nil, Description: "Range not satisfiable (Content-Range: bytes */total)"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication/signature"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song or file not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid quality tier"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Transcode or internal failure"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Transcoder or source unavailable"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/covers/{id}",
			Summary:     "Cover image",
			Description: "Returns a cover image for an album, artist, playlist (pl-<id>) or FM cover id with ETag, Last-Modified, conditional requests and Range support. Album/artist cover ids from API objects include a content-hash suffix (<id>~<hash>); matching versioned URLs are cached for one year with immutable, while unversioned ids keep max-age=86400. Supports global image query parameters width, height and format (jpeg, png, webp, avif) for on-the-fly resizing and conversion. When format is omitted, the Accept header is used as a fallback to choose AVIF or WebP when preferred.",
			Tag:         TagMedia,
			Auth:        AuthUserOrSigned,
			Handler:     (*Server).handleCover,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Cover art id from a song/album/artist/playlist object (album/artist ids may include a ~<hash> suffix)", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "size", Type: "integer", Description: "Optional size hint in pixels (server may return the original)"},
				{Name: "width", Type: "integer", Description: "Optional output width in pixels (1-4096; alias w). Height scales proportionally when only width is set"},
				{Name: "height", Type: "integer", Description: "Optional output height in pixels (1-4096; alias h). Width scales proportionally when only height is set; with both width and height the image is fitted inside the box preserving aspect ratio"},
				{Name: "format", Type: "string", Description: "Optional output format: jpeg, jpg, png, webp or avif (alias fmt). Omitted keeps the source format", Enum: []string{"jpeg", "jpg", "png", "webp", "avif"}},
				{Name: "uid", Type: "string", Description: "Signed media user id"},
				{Name: "exp", Type: "integer", Description: "Signed media expiry (Unix seconds)"},
				{Name: "sig", Type: "string", Description: "Signed media HMAC signature"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, Description: "Cover image (JPEG by default; width/height/format may convert it)", MediaTypes: []string{"image/jpeg", "image/png", "image/webp", "image/avif"}},
				{Status: http.StatusPartialContent, Type: nil, Description: "Partial cover image", MediaTypes: []string{"image/jpeg", "image/png", "image/webp", "image/avif"}},
				{Status: http.StatusNotModified, Type: nil, Description: "Cover unchanged"},
				{Status: http.StatusRequestedRangeNotSatisfiable, Type: nil, Description: "Range not satisfiable (Content-Range: bytes */total)"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication/signature"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Cover not found"},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Quality tiers
// ---------------------------------------------------------------------------

func mediaValidQuality(q string) bool {
	switch q {
	case "original", "256", "320", "1411", "2304", "4608", "9216":
		return true
	}
	return false
}

// mediaNormalizeQuality applies the default and validates the tier.
func mediaNormalizeQuality(raw, def string) (string, bool) {
	q := strings.ToLower(strings.TrimSpace(raw))
	if q == "" {
		q = def
	}
	if !mediaValidQuality(q) {
		return "", false
	}
	return q, true
}

// mediaQualityPlan maps a quality tier to transcode.Plan inputs. For original,
// direct-playable sources are requested as "raw" so Plan serves them unchanged;
// unsupported containers fall back to MP3 320k per the contract.
func mediaQualityPlan(quality, suffix, codec string) (format, bitRate string) {
	switch quality {
	case "original":
		if media.BrowserPlayable(suffix) && media.PlayableCodec(codec) {
			return "raw", ""
		}
		return "mp3", "320"
	case "256":
		return "mp3", "256"
	case "320":
		return "mp3", "320"
	case "1411":
		return "flac", "1411"
	case "2304":
		return "flac", "2304"
	case "4608":
		return "flac", "4608"
	case "9216":
		return "flac", "9216"
	}
	return "raw", ""
}

func mediaTranscodeContainer(format string) string {
	if format == "opus" {
		return "ogg"
	}
	return format
}

func mediaTranscodeContentType(format string) string {
	switch format {
	case "mp3":
		return "audio/mpeg"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	case "opus", "ogg":
		return "audio/ogg"
	case "wav":
		return "audio/wav"
	}
	return ""
}

func mediaIsLossyFormat(format string) bool {
	switch format {
	case "mp3", "aac", "opus":
		return true
	}
	return false
}

func mediaIsDSDSuffix(suffix string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(suffix, "."))) {
	case "dsf", "dff":
		return true
	}
	return false
}

func mediaSourceFormat(t store.Track, path string) string {
	format := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(t.Suffix, ".")))
	if format == "" {
		format = strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	}
	return format
}

func mediaStringPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func mediaIntPtr(v int) *int {
	if v <= 0 {
		return nil
	}
	return &v
}

// ---------------------------------------------------------------------------
// Track resolution / path helpers
// ---------------------------------------------------------------------------

// resolveOnlineRef reports whether id is a plugin temporary song or a
// virtual source reference that can be proxied now. Downloaded online
// references resolve through resolveTrack first.
func (s *Server) resolveOnlineRef(ctx context.Context, id string) (prefix, sourceID string, ok bool) {
	if s.online == nil || !s.online.Enabled() {
		return "", "", false
	}
	if s.store != nil {
		if pt, err := s.store.PluginTrack(ctx, id); err == nil {
			if pt.Prefix == "" || pt.RemoteID == "" || s.hiddenLocalTrack(ctx, pt.ID) {
				return "", "", false
			}
			return pt.Prefix, pt.RemoteID, true
		}
	}
	prefix, sourceID, ok = s.online.ParseRef(id)
	if !ok {
		return "", "", false
	}
	if name, found := s.online.SourceName(prefix); !found {
		return "", "", false
	} else if s.hiddenLocalOrigin(ctx, name, sourceID) {
		return "", "", false
	}
	return prefix, sourceID, true
}

func (s *Server) mediaTrackPlayable(ctx context.Context, id string) bool {
	if t, ok := s.resolveTrack(ctx, id); ok && t.FilePath != "" {
		return true
	}
	_, _, ok := s.resolveOnlineRef(ctx, id)
	return ok
}

// mediaTrackPath resolves a library-relative track path safely under the
// library root.
func (s *Server) mediaTrackPath(t *store.Track) (string, error) {
	root, err := filepath.Abs(s.libraryRoot)
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(t.FilePath)))
	if err != nil || !strings.HasPrefix(path, root+string(filepath.Separator)) {
		return "", errMediaInvalidPath
	}
	return path, nil
}

func mediaAttachmentDisposition(filename string) string {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "download"
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if disposition == "" {
		return `attachment; filename="download"`
	}
	return disposition
}

// ---------------------------------------------------------------------------
// Playback decision
// ---------------------------------------------------------------------------

func (s *Server) handleSongPlayback(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Song id is required", nil)
		return
	}
	quality, ok := mediaNormalizeQuality(r.URL.Query().Get("quality"), mediaDefaultPlaybackQuality)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid quality tier", nil)
		return
	}

	decision := PlaybackDecision{
		SongID:  id,
		Quality: quality,
	}
	pathID := id
	params := url.Values{"quality": {quality}}

	if t, found := s.resolveTrack(r.Context(), id); found && t.FilePath != "" {
		decision.SongID = t.ID
		pathID = t.ID
		if s.online != nil {
			s.online.PromotePlayingTrack(r.Context(), t.ID)
		}
		s.mediaLocalPlaybackDecision(&decision, *t, quality)
	} else if _, _, online := s.resolveOnlineRef(r.Context(), id); online {
		decision.Mode = "online"
	} else {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}

	escapedID := url.PathEscape(pathID)
	streamURL, expiresAt := s.SignedMediaURL(r, mediaKindStream, user.ID,
		"/api/v1/songs/"+escapedID+"/stream", params, 0)
	// Mint the download URL with the same expiry instant as the stream URL.
	downloadURL, _ := s.SignedMediaURL(r, mediaKindDownload, user.ID,
		"/api/v1/songs/"+escapedID+"/download", params, time.Until(expiresAt))
	decision.StreamURL = streamURL
	decision.DownloadURL = downloadURL
	decision.ExpiresAt = formatISO(expiresAt)
	writeJSON(w, http.StatusOK, decision)
}

func (s *Server) mediaLocalPlaybackDecision(decision *PlaybackDecision, t store.Track, quality string) {
	planFormat, planBitRate := mediaQualityPlan(quality, t.Suffix, t.Codec)
	format, bitRate, needsTranscode := transcode.Plan(t.Suffix, t.Codec, t.BitRate, planFormat, planBitRate)
	if needsTranscode {
		decision.Mode = "transcode"
		decision.Format = mediaStringPtr(mediaTranscodeContainer(format))
		decision.ContentType = mediaStringPtr(mediaTranscodeContentType(format))
		if mediaIsLossyFormat(format) {
			decision.BitRate = mediaIntPtr(bitRate)
		}
		sampleRate := t.SampleRate
		if format == "flac" && mediaIsDSDSuffix(t.Suffix) {
			sampleRate = 88200
		}
		decision.SampleRate = mediaIntPtr(sampleRate)
		decision.Size = nil
		return
	}

	decision.Mode = "direct"
	outFormat := mediaSourceFormat(t, t.FilePath)
	contentType := t.ContentType
	if contentType == "" {
		if outFormat != "" {
			contentType = media.ContentType(outFormat)
		} else {
			contentType = media.ContentType(t.FilePath)
		}
	}
	decision.Format = mediaStringPtr(outFormat)
	decision.ContentType = mediaStringPtr(contentType)
	decision.BitRate = mediaIntPtr(t.BitRate)
	decision.SampleRate = mediaIntPtr(t.SampleRate)
	if t.Size > 0 {
		size := t.Size
		decision.Size = &size
	}
}

// ---------------------------------------------------------------------------
// Signed media URL minting
// ---------------------------------------------------------------------------

func (s *Server) handleMediaURL(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req MediaURLRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}

	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "kind is required", nil)
		return
	}
	id := strings.TrimSpace(req.ID)

	var (
		path   string
		params url.Values
	)
	switch kind {
	case mediaKindStream, mediaKindDownload:
		if id == "" {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "id is required", nil)
			return
		}
		defQuality := mediaDefaultDownloadQuality
		if kind == mediaKindStream {
			defQuality = mediaDefaultPlaybackQuality
		}
		quality, valid := mediaNormalizeQuality(req.Quality, defQuality)
		if !valid {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid quality tier", nil)
			return
		}
		if !s.mediaTrackPlayable(r.Context(), id) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
			return
		}
		path = "/api/v1/songs/" + url.PathEscape(id) + "/" + kind
		params = url.Values{"quality": {quality}}
	case mediaKindCover:
		if id == "" {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "id is required", nil)
			return
		}
		if !validCoverID(id) {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid cover id", nil)
			return
		}
		if req.Size < 0 {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "size must be positive", nil)
			return
		}
		path = "/api/v1/covers/" + url.PathEscape(id)
		params = url.Values{}
		if req.Size > 0 {
			params.Set("size", strconv.Itoa(req.Size))
		}
		if !mediaAddImageParams(params, req, w, http.StatusUnprocessableEntity) {
			return
		}
	case mediaKindAvatar:
		path = "/api/v1/me/avatar"
		params = url.Values{}
		if !mediaAddImageParams(params, req, w, http.StatusUnprocessableEntity) {
			return
		}
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Unsupported media kind", nil)
		return
	}

	ttl := time.Duration(req.TTL) * time.Second
	if req.TTL <= 0 {
		ttl = 0
	}
	rawURL, expiresAt := s.SignedMediaURL(r, kind, user.ID, path, params, ttl)
	writeJSON(w, http.StatusOK, MediaURLResponse{
		URL:       rawURL,
		ExpiresAt: formatISO(expiresAt),
	})
}

// mediaAddImageParams validates optional image transformation fields from a
// media-url request and appends them to the signed query parameters.
func mediaAddImageParams(params url.Values, req MediaURLRequest, w http.ResponseWriter, status int) bool {
	if req.Width < 0 || req.Height < 0 ||
		req.Width > imagetransform.MaxDimension || req.Height > imagetransform.MaxDimension {
		writeError(w, status, CodeValidationFailed,
			fmt.Sprintf("width and height must be between 1 and %d", imagetransform.MaxDimension), nil)
		return false
	}
	if req.Width > 0 {
		params.Set("width", strconv.Itoa(req.Width))
	}
	if req.Height > 0 {
		params.Set("height", strconv.Itoa(req.Height))
	}
	if raw := strings.TrimSpace(req.Format); raw != "" {
		format, _, ok := imagetransform.NormalizeFormat(raw)
		if !ok || format == "" {
			writeError(w, status, CodeValidationFailed,
				"format must be jpeg, jpg, png, webp or avif", nil)
			return false
		}
		params.Set("format", format)
	}
	return true
}

// ---------------------------------------------------------------------------
// Stream
// ---------------------------------------------------------------------------

func (s *Server) handleSongStream(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireMediaUser(w, r, mediaKindStream); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Song id is required", nil)
		return
	}
	quality, ok := mediaNormalizeQuality(r.URL.Query().Get("quality"), mediaDefaultPlaybackQuality)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid quality tier", nil)
		return
	}

	if t, found := s.resolveTrack(r.Context(), id); found && t.FilePath != "" {
		if s.online != nil {
			s.online.PromotePlayingTrack(r.Context(), t.ID)
		}
		s.serveMediaTrack(w, r, *t, quality, false)
		return
	}
	if s.serveOnlineMedia(w, r, id, false) {
		return
	}
	writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
}

func (s *Server) handleSongPrewarm(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Song id is required", nil)
		return
	}
	var req PrewarmRequest
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, CodeBadRequest, err.Error(), nil)
			return
		}
	}
	quality, ok := mediaNormalizeQuality(req.Quality, mediaDefaultPlaybackQuality)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid quality tier", nil)
		return
	}
	if t, found := s.resolveTrack(r.Context(), id); found && t.FilePath != "" {
		s.prewarmLocalTrack(w, r, *t, quality, user.ID)
		return
	}
	if _, _, online := s.resolveOnlineRef(r.Context(), id); online {
		writeJSON(w, http.StatusOK, PrewarmResponse{State: "skipped", Mode: "online"})
		return
	}
	if s.store != nil && !s.hiddenLocalTrack(r.Context(), id) {
		if _, err := s.store.PluginTrack(r.Context(), id); err == nil {
			writeJSON(w, http.StatusOK, PrewarmResponse{State: "skipped", Mode: "online"})
			return
		}
	}
	writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
}

func (s *Server) prewarmLocalTrack(w http.ResponseWriter, r *http.Request, t store.Track, quality, userID string) {
	path, err := s.mediaTrackPath(&t)
	if err != nil {
		s.log.Warn("prewarm track path invalid", "id", t.ID, "path", t.FilePath, "err", err)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Invalid track path", nil)
		return
	}
	planFormat, planBitRate := mediaQualityPlan(quality, t.Suffix, t.Codec)
	format, bitRate, needsTranscode := transcode.Plan(t.Suffix, t.Codec, t.BitRate, planFormat, planBitRate)
	if !needsTranscode {
		writeJSON(w, http.StatusOK, PrewarmResponse{
			State:      "skipped",
			Mode:       "direct",
			Format:     mediaSourceFormat(t, path),
			BitRate:    t.BitRate,
			SampleRate: t.SampleRate,
		})
		return
	}
	if s.transcoder == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Transcoding is unavailable", nil)
		return
	}
	state, err := s.transcoder.Prewarm(transcode.Input{
		Key:   t.ID,
		Path:  path,
		MTime: t.FileMTime,
	}, format, bitRate, 0, userID)
	if err != nil {
		s.log.Warn("prewarm transcode failed", "id", t.ID, "format", format, "err", err)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not start prewarm", nil)
		return
	}
	sampleRate := t.SampleRate
	if format == "flac" && mediaIsDSDSuffix(t.Suffix) {
		sampleRate = 88200
	}
	outBitRate := 0
	if mediaIsLossyFormat(format) {
		outBitRate = bitRate
	}
	writeJSON(w, http.StatusOK, PrewarmResponse{
		State:      state,
		Mode:       "transcode",
		Format:     mediaTranscodeContainer(format),
		BitRate:    outBitRate,
		SampleRate: sampleRate,
	})
}

// serveMediaTrack serves a local track either directly or through the shared
// transcode cache. attachment adds a Content-Disposition header for downloads.
func (s *Server) serveMediaTrack(w http.ResponseWriter, r *http.Request, t store.Track, quality string, attachment bool) {
	if t.FilePath == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "Track file is not available", nil)
		return
	}
	path, err := s.mediaTrackPath(&t)
	if err != nil {
		s.log.Warn("media track path invalid", "id", t.ID, "path", t.FilePath, "err", err)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Invalid track path", nil)
		return
	}

	planFormat, planBitRate := mediaQualityPlan(quality, t.Suffix, t.Codec)
	format, bitRate, needsTranscode := transcode.Plan(t.Suffix, t.Codec, t.BitRate, planFormat, planBitRate)
	if needsTranscode {
		if s.transcoder == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Transcoding is unavailable", nil)
			return
		}
		if attachment {
			base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			ext := mediaTranscodeContainer(format)
			if ext == "" {
				ext = format
			}
			w.Header().Set("Content-Disposition", mediaAttachmentDisposition(base+"."+ext))
		}
		if err := s.transcoder.ServeAt(w, r, t.ID, path, t.FileMTime, format, bitRate, 0,
			transcode.ServeOptions{SampleRate: t.SampleRate, DurationSeconds: float64(t.Duration)}); err != nil {
			s.log.Warn("stream transcode failed", "id", t.ID, "suffix", t.Suffix, "format", format, "err", err)
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Transcode failed", nil)
		}
		return
	}

	f, err := os.Open(path)
	if err != nil {
		s.log.Warn("stream file missing", "id", t.ID, "path", t.FilePath, "err", err)
		writeError(w, http.StatusNotFound, CodeNotFound, "Track file not found", nil)
		return
	}
	defer f.Close()

	name := filepath.Base(path)
	contentType := t.ContentType
	if contentType == "" {
		contentType = media.ContentType(path)
	}
	if attachment {
		w.Header().Set("Content-Disposition", mediaAttachmentDisposition(name))
	}
	w.Header().Set("Content-Type", contentType)
	if st, statErr := f.Stat(); statErr == nil {
		media.SetOutputMeta(w.Header(), mediaSourceFormat(t, path), t.BitRate, t.SampleRate, st.Size(), false)
	}
	if err := media.ServeFile(w, r, f, name, contentType); err != nil {
		s.log.Warn("serve media file failed", "id", t.ID, "err", err)
	}
}

// serveOnlineMedia proxies/fetches a plugin temporary song or virtual source
// reference. It returns false when id is not a resolvable online reference,
// before writing anything to w.
func (s *Server) serveOnlineMedia(w http.ResponseWriter, r *http.Request, id string, attachment bool) bool {
	var pt *store.PluginTrack
	if s.store != nil && !s.hiddenLocalTrack(r.Context(), id) {
		if v, err := s.store.PluginTrack(r.Context(), id); err == nil {
			pt = &v
		}
	}
	if pt != nil {
		if s.online == nil || !s.online.Enabled() {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Sources are disabled", nil)
			return true
		}
		if attachment {
			w.Header().Set("Content-Disposition", mediaAttachmentDisposition(id+".m4a"))
		}
		if err := s.online.ServePluginTrack(w, r, *pt); err != nil {
			s.log.Warn("plugin track stream failed", "id", id, "err", err)
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Cannot play track", nil)
		}
		return true
	}

	prefix, sourceID, ok := s.resolveOnlineRef(r.Context(), id)
	if !ok {
		return false
	}
	if attachment {
		safe := strings.NewReplacer(":", "-", "/", "-", "\\", "-", "?", "-", "&", "-").
			Replace(id)
		if safe == "" {
			safe = "online"
		}
		w.Header().Set("Content-Disposition", mediaAttachmentDisposition(safe+".m4a"))
	}
	if err := s.online.Serve(w, r, prefix, sourceID); err != nil {
		s.log.Warn("online stream failed", "id", id, "prefix", prefix, "err", err)
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Cannot play track", nil)
	}
	return true
}

// ---------------------------------------------------------------------------
// Download
// ---------------------------------------------------------------------------

func (s *Server) handleSongDownload(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireMediaUser(w, r, mediaKindDownload); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Song id is required", nil)
		return
	}
	quality, ok := mediaNormalizeQuality(r.URL.Query().Get("quality"), mediaDefaultDownloadQuality)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid quality tier", nil)
		return
	}

	if t, found := s.resolveTrack(r.Context(), id); found && t.FilePath != "" {
		s.serveMediaTrack(w, r, *t, quality, true)
		return
	}
	if s.serveOnlineMedia(w, r, id, true) {
		return
	}
	writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
}

// ---------------------------------------------------------------------------
// Covers
// ---------------------------------------------------------------------------

func (s *Server) handleCover(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireMediaUser(w, r, mediaKindCover); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	baseID, version := libraryfs.SplitCoverVersion(id)
	if baseID == covergrid.FMID {
		covergrid.ServeFM(w, r)
		return
	}
	if !validCoverID(id) {
		writeError(w, http.StatusNotFound, CodeNotFound, "Cover not found", nil)
		return
	}
	if s.store != nil {
		if strings.HasPrefix(baseID, "al-") {
			if album, err := s.store.Album(r.Context(), baseID); err != nil || album.SongCount <= 0 {
				writeError(w, http.StatusNotFound, CodeNotFound, "Cover not found", nil)
				return
			}
		} else if strings.HasPrefix(baseID, "ar-") {
			if stats, err := s.store.ArtistStats(r.Context(), baseID); err != nil ||
				(stats.SongCount == 0 && stats.AlbumCount == 0) {
				writeError(w, http.StatusNotFound, CodeNotFound, "Cover not found", nil)
				return
			}
		}
	}

	path := filepath.Join(s.coversDir, baseID+".jpg")
	if strings.HasPrefix(baseID, online.OnlineCoverPrefix) && s.online != nil && s.online.Enabled() {
		if st, err := os.Stat(path); err != nil || st.Size() == 0 {
			if err := s.online.EnsureOnlineCover(r.Context(), baseID, path); err != nil && s.log != nil {
				s.log.Warn("online cover fetch failed", "id", baseID, "err", err)
			}
		}
	}
	if _, err := os.Stat(path); err != nil {
		path = s.mediaPlaylistCoverFile(r.Context(), baseID)
	}

	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, CodeNotFound, "Cover not found", nil)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeError(w, http.StatusNotFound, CodeNotFound, "Cover not found", nil)
		return
	}

	pendingMeta := false
	if s.store != nil && strings.HasPrefix(baseID, "al-") {
		if pending, err := s.store.AlbumMetadataPending(r.Context(), baseID); err == nil {
			pendingMeta = pending
		}
	}
	w.Header().Set("Content-Type", "image/jpeg")
	switch {
	case strings.HasPrefix(baseID, "pl-") || pendingMeta:
		// Playlist grids and albums with unscraped tracks may change soon.
		w.Header().Set("Cache-Control", "private, no-cache")
	case version != "" && version == libraryfs.CoverHash(s.coversDir, baseID):
		w.Header().Set("Cache-Control", coverCacheImmut)
	case version != "":
		// A stale or unknown hash must not poison a long-lived immutable entry.
		w.Header().Set("Cache-Control", "public, max-age=60")
	default:
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	_ = media.ServeFileWithModTime(w, r, f, baseID+".jpg", "image/jpeg", st.ModTime())
}

// mediaPlaylistCoverFile returns the image to serve for a playlist cover id:
// the uploaded file, otherwise a grid of the album art of its first entries.
// Only local album rows are considered so a playlist of undownloaded tracks
// cannot trigger source lookups on every cover request.
func (s *Server) mediaPlaylistCoverFile(ctx context.Context, coverID string) string {
	path := filepath.Join(s.coversDir, coverID+".jpg")
	if st, err := os.Stat(path); err == nil && !st.IsDir() && st.Size() > 0 {
		return path
	}
	playlistID := strings.TrimPrefix(coverID, "pl-")
	if playlistID == coverID || s.store == nil {
		return path
	}
	albums, err := s.store.PlaylistAlbums(ctx, playlistID)
	if err != nil {
		return path
	}
	var covers []string
	for _, id := range albums {
		if len(covers) == 4 {
			break
		}
		cover := libraryfs.CoverPath(s.coversDir, id)
		if st, err := os.Stat(cover); err == nil && st.Size() > 0 {
			covers = append(covers, cover)
		}
	}
	switch len(covers) {
	case 0:
		return path
	case 1:
		return covers[0]
	}
	grid := filepath.Join(s.coversDir, coverID+".grid.jpg")
	if covergrid.Ensure(ctx, grid, covers) {
		return grid
	}
	return covers[0]
}
