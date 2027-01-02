package scanner

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

type ffprobeOut struct {
	Format struct {
		Duration string            `json:"duration"`
		BitRate  string            `json:"bit_rate"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
	Streams []struct {
		CodecType        string      `json:"codec_type"`
		CodecName        string      `json:"codec_name"`
		SampleRate       json.Number `json:"sample_rate"`
		Channels         json.Number `json:"channels"`
		BitsPerSample    json.Number `json:"bits_per_sample"`
		BitsPerRawSample json.Number `json:"bits_per_raw_sample"`
		Disposition      struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
}

func probeFile(ctx context.Context, path string) (*ffprobeOut, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error",
		"-print_format", "json", "-show_format", "-show_streams", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}
	var parsed ffprobeOut
	dec := json.NewDecoder(strings.NewReader(string(out)))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return nil, err
	}
	// Tag keys vary in case between containers.
	lower := make(map[string]string, len(parsed.Format.Tags))
	for k, v := range parsed.Format.Tags {
		lower[strings.ToLower(k)] = v
	}
	parsed.Format.Tags = lower
	return &parsed, nil
}

// ValidateAudioFile checks that path holds a decodable audio stream with a
// non-zero duration. It is used to reject an upload before touching the old
// library file.
// FileMD5 returns the content hash of an audio file.
func FileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Scanner) ValidateAudioFile(ctx context.Context, path string) error {
	probe, err := probeFile(ctx, path)
	if err != nil {
		return err
	}
	if parseFloat(probe.Format.Duration) <= 0 {
		return errors.New("no duration")
	}
	for _, st := range probe.Streams {
		if st.CodecType == "audio" {
			return nil
		}
	}
	return errors.New("no audio stream")
}

func (s *Scanner) buildTrack(ctx context.Context, lib store.Library, path, rel, ext, contentType string) (store.Track, string, error) {
	base, err := s.store.MetadataByPath(ctx, lib.ID, rel)
	if err != nil {
		return store.Track{}, "", err
	}
	return s.buildTrackWithBase(ctx, lib, path, rel, ext, contentType, base)
}

// With a base, only technical properties come from the file.
func (s *Scanner) buildTrackWithBase(ctx context.Context, lib store.Library, path, rel, ext, contentType string, base *store.Track) (store.Track, string, error) {
	probe, err := probeFile(ctx, path)
	if err != nil {
		return store.Track{}, "", err
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		return store.Track{}, "", statErr
	}
	md5sum, md5Err := FileMD5(path)
	if md5Err != nil {
		return store.Track{}, "", md5Err
	}

	tags := probe.Format.Tags
	if ext == ".wav" {
		// RIFF INFO is often GBK; ffprobe has already replaced those bytes with
		// U+FFFD, so read the chunk itself and recover the names.
		applyWAVInfo(tags, path)
	}
	var (
		artist, albumArtist, album, title, genre, sortTitle string
		number, discNo, year                                int
		artistID, albumID                                   string
		artists                                             []store.ArtistRef
	)
	if base != nil {
		// Replacement inherits the existing library metadata and IDs. New file
		// tags must never move the song to another artist/album or rename it.
		artist = firstNonEmpty(base.ArtistCredit, base.ArtistName, "Unknown")
		albumArtist = firstNonEmpty(base.AlbumArtistName, artist)
		album = firstNonEmpty(base.AlbumName, albumArtist)
		title = firstNonEmpty(base.Title, "Unknown")
		sortTitle = base.SortTitle
		number, discNo, year, genre = base.TrackNo, base.DiscNo, base.Year, base.Genre
		artistID = base.ArtistID
		artists = append([]store.ArtistRef(nil), base.Artists...)
		if len(artists) == 0 && artistID != "" {
			artists = []store.ArtistRef{{ID: artistID, Name: artist, Role: "primary"}}
		}
		albumID = base.AlbumID
		if albumID == "" {
			albumID = idFor("al", albumArtist+"\x00"+album)
		}
	} else {
		pathArtist, pathAlbum := pathArtistAlbum(rel)
		rawArtist := cleanTag(tags["artist"])
		rawAlbumArtist := cleanTag(tags["album_artist"])
		rawAlbum := cleanTag(tags["album"])
		rawTitle := cleanTag(tags["title"])
		artist = firstNonEmpty(rawArtist, rawAlbumArtist,
			pathArtist, textutil.CleanText(parentDir(rel)))
		// The album belongs to the album artist, not to a collaboration credit:
		// "G.E.M.;周興哲" must not fork 摩天動物園 into a second album, and a
		// compilation keeps one album even when every track names its own singer.
		albumArtist = firstNonEmpty(rawAlbumArtist, artist)
		album = firstNonEmpty(rawAlbum, pathAlbum, albumArtist)
		title = firstNonEmpty(rawTitle, textutil.CleanText(libraryfs.TitleFromName(path)))
		number = trackNo(tags["track"], path)
		if n, cleaned := libraryfs.SplitTrackTitle(title, number); n > 0 {
			title = cleaned
			if number == 0 {
				number = n
			}
		}
		discNo = libraryfs.LeadingInt(tags["disc"])
		year = yearFrom(tags["date"])
		genre = tags["genre"]
		sortTitle = title

		parts := textutil.ArtistParts(artist)
		if len(parts) == 0 {
			parts = []string{artist}
		}
		for i, part := range parts {
			id := idFor("ar", part)
			role := ""
			if i == 0 {
				role = "primary"
				artistID = id
			}
			if err := s.store.UpsertArtist(ctx, store.Artist{
				ID: id, Name: part, SortName: part,
			}); err != nil {
				return store.Track{}, "", err
			}
			artists = append(artists, store.ArtistRef{ID: id, Name: part, Role: role})
		}
		albumArtistPrimary := albumArtist
		if parts := textutil.ArtistParts(albumArtist); len(parts) > 0 {
			albumArtistPrimary = parts[0]
		}
		albumArtistID := idFor("ar", albumArtistPrimary)
		albumID = idFor("al", albumArtist+"\x00"+album)

		for _, a := range []struct{ id, name string }{{albumArtistID, albumArtistPrimary}} {
			if err := s.store.UpsertArtist(ctx, store.Artist{
				ID: a.id, Name: a.name, SortName: a.name,
			}); err != nil {
				return store.Track{}, "", err
			}
		}
		if err := s.store.UpsertAlbum(ctx, store.Album{
			ID: albumID, Name: album, ArtistID: albumArtistID, ArtistName: albumArtist,
			Year: year, CoverArtID: albumID,
		}); err != nil {
			return store.Track{}, "", err
		}
	}
	if sortTitle == "" {
		sortTitle = title
	}

	duration := parseFloat(probe.Format.Duration)
	if duration == 0 {
		return store.Track{}, "", errors.New("no duration")
	}

	bitRate := 0
	if v, err := strconv.Atoi(probe.Format.BitRate); err == nil {
		bitRate = v / 1000
	}
	sampleRate := 0
	channels := 0
	bitDepth := 0
	codec := ""
	for _, st := range probe.Streams {
		if st.CodecType == "audio" {
			codec = strings.ToLower(st.CodecName)
			sampleRate = intOf(st.SampleRate)
			channels = intOf(st.Channels)
			bitDepth = intOf(st.BitsPerRawSample)
			if bitDepth == 0 {
				bitDepth = intOf(st.BitsPerSample)
			}
			break
		}
	}

	return store.Track{
		ID:              idFor("so", rel),
		LibraryID:       lib.ID,
		ArtistID:        artistID,
		ArtistCredit:    artist,
		Artists:         artists,
		AlbumID:         albumID,
		ArtistName:      artist,
		AlbumArtistName: albumArtist,
		AlbumName:       album,
		Title:           title,
		SortTitle:       sortTitle,
		TrackNo:         number,
		DiscNo:          discNo,
		Year:            year,
		Genre:           genre,
		Duration:        duration,
		Size:            info.Size(),
		FileMTime:       info.ModTime().UnixNano(),
		FileMD5:         md5sum,
		Suffix:          strings.TrimPrefix(ext, "."),
		ContentType:     contentType,
		BitRate:         bitRate,
		BitDepth:        bitDepth,
		Codec:           codec,
		SampleRate:      sampleRate,
		Channels:        channels,
		FilePath:        rel,
		OriginType:      "",
		OriginID:        "",
		DownloadState:   "done",
	}, embeddedLyrics(tags), nil
}

// ReplaceTrackFile re-probes a replacement audio file and updates the existing
// track row in place. old.ID, artist/album/title metadata, playlists, favorites,
// play history, lyrics and notes are preserved; only file properties are
// rebuilt from the new file.
func (s *Scanner) ReplaceTrackFile(ctx context.Context, lib store.Library, old store.Track, path, rel, ext, contentType string) (store.Track, error) {
	t, _, err := s.buildTrackWithBase(ctx, lib, path, rel, ext, contentType, &old)
	if err != nil {
		return store.Track{}, err
	}
	t.ID = old.ID
	id, err := s.store.UpsertTrack(ctx, t)
	if err != nil {
		return store.Track{}, err
	}
	if id != old.ID {
		return store.Track{}, fmt.Errorf("track id changed from %s to %s", old.ID, id)
	}
	if err := s.store.RefreshAlbumStats(ctx); err != nil {
		s.log.Warn("refresh album stats after replace", "id", old.ID, "err", err)
	}
	s.ensureCovers(ctx, map[string]string{t.AlbumID: path})
	if fresh, err := s.store.Track(ctx, old.ID); err == nil {
		t = *fresh
	}
	s.notifyChange()
	return t, nil
}

// ---------------------------------------------------------------------------
// covers
// ---------------------------------------------------------------------------

// cleanTag drops mojibake tag values so the caller can fall back to the file
// name or directory. A tag with U+FFFD (GBK decoded lossily by ffprobe) is not
// better than the path, which is usually clean on an organized library.
var tagQualityPrefix = regexp.MustCompile(`(?i)^(?:\s*[\(\[【（][^)\]】）]*(?:hi-?res|无损|高清|4k|hq)[^)\]】）]*[\)\]】）]\s*)+`)

func cleanTag(v string) string {
	v = textutil.CleanText(v)
	if textutil.LooksMojibake(v) {
		return ""
	}
	v = strings.TrimSpace(v)
	v = strings.TrimSpace(tagQualityPrefix.ReplaceAllString(v, ""))
	return v
}

// pathArtistAlbum derives the artist and album from an organized path:
// <Artist>/<Album>/... . The staging area has no such shape, so it falls back
// to the immediate parent directory for the album.
func pathArtistAlbum(rel string) (artist, album string) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 0 || parts[0] == ".incoming" {
		return "", ""
	}
	if len(parts) >= 3 {
		return parts[0], parts[1]
	}
	return "", parentDir(rel)
}

// stateNeedsReprobe reports whether a stored row carries names that are known
// to be corrupted (GBK tags ffprobe replaced with U+FFFD). Those rows must be
// re-probed even though the file itself did not change.
func stateNeedsReprobe(st *store.TrackState) bool {
	return textutil.LooksMojibake(st.Title) || textutil.LooksMojibake(st.ArtistName) ||
		textutil.LooksMojibake(st.AlbumName)
}

func idFor(prefix, key string) string {
	return store.CatalogID(prefix, key)
}

func parentDir(rel string) string {
	parent := filepath.Dir(rel)
	if parent == "." || parent == string(filepath.Separator) {
		return "Unknown"
	}
	return filepath.Base(parent)
}

func trackNo(tag, name string) int {
	if n := libraryfs.LeadingInt(tag); n > 0 {
		return n
	}
	return libraryfs.TrackNoFromName(name)
}

func yearFrom(date string) int {
	if len(date) >= 4 {
		if n, err := strconv.Atoi(date[:4]); err == nil {
			return n
		}
	}
	return 0
}

func parseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func intOf(n json.Number) int {
	v, _ := n.Int64()
	return int(v)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return "Unknown"
}
