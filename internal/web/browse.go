package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

var browseCoverRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type browseArtist struct {
	CreatedAt  string `json:"createdAt"`
	Bio        string `json:"bio,omitempty"`
	Aliases    string `json:"aliases,omitempty"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Cover      string `json:"cover"`
	AlbumCount int    `json:"albumCount"`
	SongCount  int    `json:"songCount"`
}

type browseAlbum struct {
	CreatedAt string  `json:"createdAt"`
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	ArtistID  string  `json:"artistId"`
	Artist    string  `json:"artist"`
	Year      int     `json:"year"`
	SongCount int     `json:"songCount"`
	Duration  float64 `json:"duration"`
	Cover     string  `json:"cover"`
}

type browseSong struct {
	AlbumArtist    string            `json:"albumArtist"`
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	ArtistID       string            `json:"artistId"`
	Artist         string            `json:"artist"`
	Artists        []store.ArtistRef `json:"artists"`
	AlbumID        string            `json:"albumId"`
	Album          string            `json:"album"`
	Track          int               `json:"track"`
	Disc           int               `json:"disc"`
	Year           int               `json:"year"`
	Duration       float64           `json:"duration"`
	Suffix         string            `json:"suffix"`
	BitRate        int               `json:"bitRate"`
	Size           int64             `json:"size"`
	FileMTime      int64             `json:"fileMTime"`
	Source         string            `json:"source"`
	OriginType     string            `json:"originType"`
	OriginID       string            `json:"originId"`
	OriginURL      string            `json:"originUrl"`
	Staged         bool              `json:"staged"`
	Locked         bool              `json:"locked"`
	Note           string            `json:"note"`
	Cover          string            `json:"cover"`
	CreatedAt      string            `json:"createdAt"`
	QualityStatus  string            `json:"qualityStatus,omitempty"`
	QualityVerdict string            `json:"qualityVerdict,omitempty"`
}

type browseCounts struct {
	Artists int `json:"artists"`
	Albums  int `json:"albums"`
	Songs   int `json:"songs"`
}

type browseResponse struct {
	Artist  *browseArtist  `json:"artist,omitempty"`
	Album   *browseAlbum   `json:"album,omitempty"`
	Artists []browseArtist `json:"artists"`
	Albums  []browseAlbum  `json:"albums"`
	Songs   []browseSong   `json:"songs"`
	Total   int            `json:"total"`
	Page    int            `json:"page"`
	PerPage int            `json:"perPage"`
	Counts  browseCounts   `json:"counts"`
}

const (
	browseDefaultPerPage = 60
	browseMaxPerPage     = 200
)

// handleLibraryBrowse returns one page of albums, artists or songs. The old
// endpoint returned the whole catalog and made the SPA render 14k rows at once.
func (s *Server) handleLibraryBrowse(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}

	ctx := r.Context()
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	switch kind {
	case "", "albums":
		kind = "albums"
	case "artists", "songs":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown kind"})
		return
	}

	page := queryInt(r, "page", 1)
	perPage := queryInt(r, "perPage", browseDefaultPerPage)
	if perPage > browseMaxPerPage {
		perPage = browseMaxPerPage
	}
	offset := (page - 1) * perPage
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	artistID := strings.TrimSpace(r.URL.Query().Get("artist"))
	albumID := strings.TrimSpace(r.URL.Query().Get("album"))
	sortBy := strings.TrimSpace(r.URL.Query().Get("sort"))
	sortOrder := strings.TrimSpace(r.URL.Query().Get("order"))
	if sortOrder != "desc" {
		sortOrder = "asc"
	}
	switch sortBy {
	case "", "added", "name", "release", "popular", "recent":
	case "created":
		if kind == "songs" {
			sortBy = "added"
		}
	case "albumCount":
		if kind != "artists" {
			sortBy = ""
		}
	case "songCount":
		if kind == "songs" {
			sortBy = ""
		}
	case "artist", "year", "duration":
		if kind == "artists" {
			sortBy = ""
		}
	case "title", "album", "format", "bitRate", "size":
		if kind != "songs" {
			sortBy = ""
		}
	default:
		sortBy = ""
	}
	// Albums and artists default to newest-first: the library is a download
	// catalog, so what just arrived should lead the page.
	if sortBy == "" && (kind == "albums" || kind == "artists") {
		sortBy = "added"
	}

	artists, err := s.store.ArtistCount(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list artists"})
		return
	}
	albums, err := s.store.AlbumCount(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list albums"})
		return
	}
	songs, err := s.store.TrackCount(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list songs"})
		return
	}

	out := browseResponse{
		Artists: []browseArtist{},
		Albums:  []browseAlbum{},
		Songs:   []browseSong{},
		Page:    page,
		PerPage: perPage,
		Counts:  browseCounts{Artists: artists, Albums: albums, Songs: songs},
	}

	if albumID != "" {
		a, err := s.store.Album(ctx, albumID)
		if err != nil || a.SongCount <= 0 {
			writeJSON(w, 404, map[string]string{"error": "找不到这张专辑"})
			return
		}
		out.Album = &browseAlbum{ID: a.ID, Name: a.Name, ArtistID: a.ArtistID, Artist: a.ArtistName, Year: a.Year, SongCount: a.SongCount, Duration: a.Duration, Cover: s.coverRef(a.CoverArtID), CreatedAt: a.CreatedAt}
	} else if artistID != "" {
		a, err := s.store.ArtistStats(ctx, artistID)
		if err != nil || (a.SongCount == 0 && a.AlbumCount == 0) {
			writeJSON(w, 404, map[string]string{"error": "找不到这位歌手"})
			return
		}
		out.Artist = &browseArtist{ID: a.ID, Name: a.Name, Cover: s.coverRef(a.CoverArtID), AlbumCount: a.AlbumCount, SongCount: a.SongCount, Bio: a.Bio, Aliases: a.Aliases, CreatedAt: a.CreatedAt}
	}
	switch kind {
	case "artists":
		list, total, err := s.store.ArtistPageOrdered(ctx, query, sortBy, sortOrder, perPage, offset)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list artists"})
			return
		}
		out.Total = total
		for _, a := range list {
			out.Artists = append(out.Artists, browseArtist{
				ID: a.ID, Name: a.Name, Cover: s.coverRef(a.CoverArtID),
				AlbumCount: a.AlbumCount, SongCount: a.SongCount,
				Bio: a.Bio, Aliases: a.Aliases, CreatedAt: a.CreatedAt,
			})
		}
	case "albums":
		list, total, err := s.store.AlbumPageOrdered(ctx, query, artistID, sortBy, sortOrder, perPage, offset)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list albums"})
			return
		}
		out.Total = total
		for _, a := range list {
			out.Albums = append(out.Albums, browseAlbum{
				ID: a.ID, Name: a.Name, ArtistID: a.ArtistID, Artist: a.ArtistName,
				Year: a.Year, SongCount: a.SongCount, Duration: a.Duration, Cover: s.coverRef(a.CoverArtID), CreatedAt: a.CreatedAt,
			})
		}
	case "songs":
		list, total, err := s.store.SongPage(ctx, query, artistID, albumID, sortBy, sortOrder, perPage, offset, songFilter(r, user.ID))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list songs"})
			return
		}
		out.Total = total
		ids := make([]string, 0, len(list))
		for _, t := range list {
			ids = append(ids, t.ID)
		}
		quality, _ := s.store.AudioQualitySummaries(ctx, ids)
		for _, t := range list {
			song := s.browseSong(t)
			if q, ok := quality[t.ID]; ok {
				song.QualityStatus = q.Status
				song.QualityVerdict = q.Verdict
			}
			out.Songs = append(out.Songs, song)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func queryInt(r *http.Request, name string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func (s *Server) browseSong(t store.Track) browseSong {
	source := t.OriginType
	if source == "" {
		source = "local"
	}
	cover := ""
	if t.HasCover {
		cover = s.coverRef(t.AlbumID)
	}
	originURL := ""
	if t.OriginType != "" && t.OriginID != "" {
		originURL = s.online.PageURL(t.OriginType, t.OriginID)
	}
	return browseSong{
		AlbumArtist: t.AlbumArtistName,
		ID:          t.ID, Title: t.Title, ArtistID: t.ArtistID, Artist: t.ArtistName,
		Artists: trackArtists(t),
		AlbumID: t.AlbumID, Album: t.AlbumName, Track: t.TrackNo, Disc: t.DiscNo,
		Year: t.Year, Duration: t.Duration, Suffix: t.Suffix, BitRate: t.BitRate, Size: t.Size,
		FileMTime: t.FileMTime,
		Source:    source, OriginType: t.OriginType, OriginID: t.OriginID,
		OriginURL: originURL, Staged: strings.HasPrefix(t.FilePath, libraryfs.IncomingDir+"/"),
		Locked: t.Locked, Note: t.Note, Cover: cover, CreatedAt: t.CreatedAt,
	}
}

func trackArtists(t store.Track) []store.ArtistRef {
	if len(t.Artists) > 0 {
		out := make([]store.ArtistRef, len(t.Artists))
		copy(out, t.Artists)
		return out
	}
	return []store.ArtistRef{{ID: t.ArtistID, Name: t.ArtistName, Role: "primary"}}
}

// handleLibraryCover serves the generated album cover. The scanner always
// writes a placeholder, so an album with a cover id always has a file.
func (s *Server) handleLibraryCover(w http.ResponseWriter, r *http.Request) {
	if s.currentUser(w, r) == nil {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return
	}
	s.serveLibraryCover(w, r, r.URL.Query().Get("id"))
}

func (s *Server) serveLibraryCover(w http.ResponseWriter, r *http.Request, id string) {
	if !browseCoverRe.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(libraryfs.CoverPath(libraryfs.CoversDir(s.cfg.AppDataPath()), id))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "image/jpeg")
	// Covers are replaced in place by a backfill, so force revalidation.
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	mod := time.Time{}
	if st, err := f.Stat(); err == nil {
		mod = st.ModTime()
	}
	http.ServeContent(w, r, id+".jpg", mod, f)
}

const maxCoverBackfill = 50

// handleLibraryCovers fetches thumbnails for downloaded tracks that do not have
// a sidecar image yet, then lets the scanner rebuild the album covers.
func (s *Server) handleLibraryCovers(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}

	tracks, err := s.store.AllTracks(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list songs"})
		return
	}

	fetched, skipped, failed := 0, 0, 0
	for _, t := range tracks {
		if fetched >= maxCoverBackfill {
			break
		}
		if t.OriginType == "" || t.OriginID == "" || t.FilePath == "" {
			continue
		}
		full := filepath.Join(s.libraryPath, filepath.FromSlash(t.FilePath))
		base := strings.TrimSuffix(full, filepath.Ext(full))
		if sidecarExists(base) {
			skipped++
			continue
		}
		if err := s.online.EnsureCover(r.Context(), t.OriginType, t.OriginID, base); err != nil {
			s.log.Warn("cover backfill failed", "id", t.ID, "err", err)
			failed++
			continue
		}
		fetched++
	}
	if fetched > 0 {
		s.scanner.Start(context.Background())
	}
	writeJSON(w, http.StatusOK, map[string]int{"fetched": fetched, "skipped": skipped, "failed": failed})
}

func sidecarExists(base string) bool {
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		if st, err := os.Stat(base + ext); err == nil && st.Size() > 0 {
			return true
		}
	}
	return false
}
