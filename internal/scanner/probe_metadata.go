package scanner

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

func (s *Scanner) buildTrack(ctx context.Context, lib store.Library, path, rel, ext, contentType string) (store.Track, string, error) {
	probe, err := probeFile(ctx, path)
	if err != nil {
		return store.Track{}, "", err
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		return store.Track{}, "", statErr
	}

	tags := probe.Format.Tags
	if ext == ".wav" {
		// RIFF INFO is often GBK; ffprobe has already replaced those bytes with
		// U+FFFD, so read the chunk itself and recover the names.
		applyWAVInfo(tags, path)
	}
	pathArtist, pathAlbum := pathArtistAlbum(rel)
	artist := firstNonEmpty(cleanTag(tags["artist"]), cleanTag(tags["album_artist"]),
		pathArtist, textutil.CleanText(parentDir(rel)))
	// The album belongs to the album artist, not to a collaboration credit:
	// "G.E.M.;周興哲" must not fork 摩天動物園 into a second album, and a
	// compilation keeps one album even when every track names its own singer.
	albumArtist := firstNonEmpty(cleanTag(tags["album_artist"]), artist)
	album := firstNonEmpty(cleanTag(tags["album"]), pathAlbum, albumArtist)
	title := firstNonEmpty(cleanTag(tags["title"]), textutil.CleanText(libraryfs.TitleFromName(path)))
	number := trackNo(tags["track"], path)
	if n, cleaned := libraryfs.SplitTrackTitle(title, number); n > 0 {
		title = cleaned
		if number == 0 {
			number = n
		}
	}

	artistID := idFor("ar", artist)
	albumArtistID := idFor("ar", albumArtist)
	albumID := idFor("al", albumArtist+"\x00"+album)

	for _, a := range []struct{ id, name string }{{artistID, artist}, {albumArtistID, albumArtist}} {
		if err := s.store.UpsertArtist(ctx, store.Artist{
			ID: a.id, Name: a.name, SortName: a.name,
		}); err != nil {
			return store.Track{}, "", err
		}
	}
	if err := s.store.UpsertAlbum(ctx, store.Album{
		ID: albumID, Name: album, ArtistID: albumArtistID, ArtistName: albumArtist,
		Year: yearFrom(tags["date"]), CoverArtID: albumID,
	}); err != nil {
		return store.Track{}, "", err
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
		AlbumID:         albumID,
		ArtistName:      artist,
		AlbumArtistName: albumArtist,
		AlbumName:       album,
		Title:           title,
		SortTitle:       title,
		TrackNo:         number,
		DiscNo:          libraryfs.LeadingInt(tags["disc"]),
		Year:            yearFrom(tags["date"]),
		Genre:           tags["genre"],
		Duration:        duration,
		Size:            info.Size(),
		FileMTime:       info.ModTime().UnixNano(),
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

// ---------------------------------------------------------------------------
// covers
// ---------------------------------------------------------------------------

// cleanTag drops mojibake tag values so the caller can fall back to the file
// name or directory. A tag with U+FFFD (GBK decoded lossily by ffprobe) is not
// better than the path, which is usually clean on an organized library.
func cleanTag(v string) string {
	v = textutil.CleanText(v)
	if textutil.LooksMojibake(v) {
		return ""
	}
	return strings.TrimSpace(v)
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
	sum := sha1.Sum([]byte(key))
	return prefix + "-" + hex.EncodeToString(sum[:])[:16]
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
