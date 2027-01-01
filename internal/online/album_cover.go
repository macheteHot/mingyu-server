package online

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

const (
	albumCoverPreviewTTL    = 10 * time.Minute
	maxAlbumCoverPreviews   = 20
	maxAlbumCoverCandidates = 20
)

// AlbumCoverCandidate is one plugin-supplied cover candidate in the admin
// album editor. Its image bytes stay in the signed preview store.
type AlbumCoverCandidate struct {
	Source      string `json:"source"`
	SourceLabel string `json:"sourceLabel"`
	Title       string `json:"title,omitempty"`
	Artist      string `json:"artist,omitempty"`
	Album       string `json:"album,omitempty"`
	Year        int    `json:"year,omitempty"`
}

type AlbumCoverPreview struct {
	Token      string                `json:"token"`
	AlbumID    string                `json:"albumId"`
	AlbumName  string                `json:"albumName"`
	ArtistName string                `json:"artistName"`
	Candidates []AlbumCoverCandidate `json:"candidates"`
}

type albumCoverCandidate struct {
	sourceID    string
	sourceLabel string
	title       string
	artist      string
	album       string
	year        int
	jpeg        []byte
}

type pendingAlbumCoverPreview struct {
	albumID    string
	candidates []albumCoverCandidate
	expires    time.Time
}

func albumKey(s string) string {
	s = textutil.Simplify(s)
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sameAlbumName(a, b string) bool {
	na, nb := albumKey(a), albumKey(b)
	if na == "" || nb == "" {
		return false
	}
	return na == nb || strings.Contains(na, nb) || strings.Contains(nb, na)
}

// PreviewAlbumCovers searches every enabled metadata.search plugin for album
// covers using the album's own tracks as anchors.
func (s *Service) PreviewAlbumCovers(ctx context.Context, albumID, nameOverride, artistOverride string) (AlbumCoverPreview, error) {
	if s == nil || s.store == nil {
		return AlbumCoverPreview{}, errors.New("曲库不可用")
	}
	albumID = strings.TrimSpace(albumID)
	album, err := s.store.Album(ctx, albumID)
	if err != nil {
		return AlbumCoverPreview{}, errors.New("专辑不存在")
	}
	name := strings.TrimSpace(nameOverride)
	if name == "" {
		name = strings.TrimSpace(album.Name)
	}
	artist := strings.TrimSpace(artistOverride)
	if artist == "" {
		artist = strings.TrimSpace(album.ArtistName)
	}
	if name == "" {
		return AlbumCoverPreview{}, errors.New("专辑名不能为空")
	}
	tracks, err := s.store.TracksByAlbum(ctx, albumID)
	if err != nil || len(tracks) == 0 {
		return AlbumCoverPreview{}, errors.New("专辑没有可搜索的曲目")
	}
	sources := s.enabledMetadataSources(ctx)
	if len(sources) == 0 {
		return AlbumCoverPreview{}, errors.New("没有可用的元数据插件（插件需声明 metadata.search）")
	}
	if len(tracks) > 3 {
		tracks = tracks[:3]
	}
	results := make([][]albumCoverCandidate, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Add(1)
		go func(i int, src MetadataSource) {
			defer wg.Done()
			results[i] = s.albumCoversFromSource(ctx, src, name, artist, tracks)
		}(i, src)
	}
	wg.Wait()

	var candidates []albumCoverCandidate
	for _, list := range results {
		for _, c := range list {
			if len(candidates) >= maxAlbumCoverCandidates {
				break
			}
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		if err := ctx.Err(); err != nil {
			return AlbumCoverPreview{}, err
		}
		return AlbumCoverPreview{}, errors.New("没有找到可用的专辑封面")
	}
	token, err := s.storeAlbumCoverPreview(pendingAlbumCoverPreview{
		albumID: albumID, candidates: candidates, expires: time.Now().Add(albumCoverPreviewTTL),
	})
	if err != nil {
		return AlbumCoverPreview{}, err
	}
	public := make([]AlbumCoverCandidate, 0, len(candidates))
	for _, c := range candidates {
		public = append(public, AlbumCoverCandidate{
			Source: c.sourceID, SourceLabel: c.sourceLabel, Title: c.title,
			Artist: c.artist, Album: c.album, Year: c.year,
		})
	}
	return AlbumCoverPreview{
		Token: token, AlbumID: albumID, AlbumName: name, ArtistName: artist, Candidates: public,
	}, nil
}

func (s *Service) albumCoversFromSource(ctx context.Context, src MetadataSource, albumName, artist string, tracks []store.Track) []albumCoverCandidate {
	rt := s.pluginRuntime(src.ID)
	if rt == nil || rt.err != nil || rt.needsConfig {
		return nil
	}
	label := strings.TrimSpace(src.Label)
	if label == "" {
		label = src.ID
	}
	seen := map[string]bool{}
	var out []albumCoverCandidate
	for _, t := range tracks {
		if ctx.Err() != nil || len(out) > 0 {
			break
		}
		searchCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		results, err := pluginClientFor(searchCtx, s, rt.cfg).MetadataSearch(
			searchCtx, t.ID, t.Title, artist, albumName, int(t.Duration+0.5), 5)
		cancel()
		if err != nil {
			continue
		}
		for _, r := range results {
			rawURL := strings.TrimSpace(r.CoverURL)
			if rawURL == "" || !sameAlbumName(r.Album, albumName) {
				continue
			}
			if seen[rawURL] {
				continue
			}
			seen[rawURL] = true
			data, err := s.FetchMetadataCover(ctx, src.ID, rawURL)
			if err != nil {
				continue
			}
			out = append(out, albumCoverCandidate{
				sourceID: src.ID, sourceLabel: label,
				title:  clampRunes(strings.TrimSpace(r.Title), 200),
				artist: clampRunes(strings.TrimSpace(r.Artist), 200),
				album:  clampRunes(strings.TrimSpace(r.Album), 200),
				year:   r.Year, jpeg: data,
			})
			if len(out) >= 6 {
				break
			}
		}
	}
	return out
}

func (s *Service) storeAlbumCoverPreview(p pendingAlbumCoverPreview) (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	s.albumCoverMu.Lock()
	defer s.albumCoverMu.Unlock()
	if s.albumCoverPreviews == nil {
		s.albumCoverPreviews = map[string]pendingAlbumCoverPreview{}
	}
	now := time.Now()
	for k, v := range s.albumCoverPreviews {
		if now.After(v.expires) {
			delete(s.albumCoverPreviews, k)
		}
	}
	if len(s.albumCoverPreviews) >= maxAlbumCoverPreviews {
		var oldestKey string
		var oldest time.Time
		for k, v := range s.albumCoverPreviews {
			if oldestKey == "" || v.expires.Before(oldest) {
				oldestKey, oldest = k, v.expires
			}
		}
		delete(s.albumCoverPreviews, oldestKey)
	}
	s.albumCoverPreviews[token] = p
	return token, nil
}

func (s *Service) lookupAlbumCoverPreview(token string) (pendingAlbumCoverPreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return pendingAlbumCoverPreview{}, errors.New("请先查找专辑封面")
	}
	s.albumCoverMu.Lock()
	defer s.albumCoverMu.Unlock()
	p, ok := s.albumCoverPreviews[token]
	if !ok {
		return pendingAlbumCoverPreview{}, errors.New("封面预览已过期，请重新查找")
	}
	if time.Now().After(p.expires) {
		delete(s.albumCoverPreviews, token)
		return pendingAlbumCoverPreview{}, errors.New("封面预览已过期，请重新查找")
	}
	return p, nil
}

func (s *Service) takeAlbumCoverPreview(token string) (pendingAlbumCoverPreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return pendingAlbumCoverPreview{}, errors.New("请先查找专辑封面")
	}
	s.albumCoverMu.Lock()
	defer s.albumCoverMu.Unlock()
	p, ok := s.albumCoverPreviews[token]
	if !ok {
		return pendingAlbumCoverPreview{}, errors.New("封面预览已过期，请重新查找")
	}
	delete(s.albumCoverPreviews, token)
	if time.Now().After(p.expires) {
		return pendingAlbumCoverPreview{}, errors.New("封面预览已过期，请重新查找")
	}
	return p, nil
}

// AlbumCoverCandidate returns one candidate's JPEG bytes without consuming the
// preview token.
func (s *Service) AlbumCoverCandidate(token string, index int) ([]byte, error) {
	p, err := s.lookupAlbumCoverPreview(token)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(p.candidates) {
		return nil, errors.New("封面候选不存在")
	}
	return p.candidates[index].jpeg, nil
}

// ApplyAlbumCover consumes a preview and writes the chosen cover as the
// album's artwork.
func (s *Service) ApplyAlbumCover(ctx context.Context, albumID, token string, selection int) error {
	if s == nil || s.store == nil {
		return errors.New("曲库不可用")
	}
	albumID = strings.TrimSpace(albumID)
	if _, err := s.store.Album(ctx, albumID); err != nil {
		return errors.New("专辑不存在")
	}
	p, err := s.takeAlbumCoverPreview(token)
	if err != nil {
		return err
	}
	if p.albumID != albumID {
		return errors.New("预览与专辑不匹配，请重新查找")
	}
	if selection < 0 || selection >= len(p.candidates) {
		return errors.New("无效的封面候选，请重新查找")
	}
	if err := libraryfs.SaveCover(libraryfs.CoversDir(s.dataDir), albumID, p.candidates[selection].jpeg); err != nil {
		return err
	}
	return s.store.SetAlbumCoverKind(ctx, albumID, store.CoverPlugin)
}

// UpdateAlbum rewrites all tracks of an album with a new album name, album
// artist and year, preserving the cover artwork across the identity change.
func (s *Service) UpdateAlbum(ctx context.Context, albumID, name, artistName string, year int) error {
	if s == nil || s.store == nil {
		return errors.New("曲库不可用")
	}
	albumID = strings.TrimSpace(albumID)
	name = strings.TrimSpace(name)
	artistName = strings.TrimSpace(artistName)
	if name == "" {
		return errors.New("专辑名不能为空")
	}
	if artistName == "" {
		return errors.New("专辑艺人不能为空")
	}
	if year < 0 || year > 9999 {
		year = 0
	}
	if _, err := s.store.Album(ctx, albumID); err != nil {
		return errors.New("专辑不存在")
	}
	tracks, err := s.store.TracksByAlbum(ctx, albumID)
	if err != nil {
		return err
	}
	if len(tracks) == 0 {
		return errors.New("专辑没有曲目")
	}
	oldKind := s.store.AlbumCoverKind(ctx, albumID)
	for _, t := range tracks {
		if err := s.UpdateMetadata(ctx, t.ID, t.Title, t.ArtistName, name, year, MetadataOptions{
			AlbumArtist: artistName, IncludeLocked: true,
		}); err != nil {
			return fmt.Errorf("更新曲目 %s 失败: %w", t.Title, err)
		}
	}
	fresh, err := s.store.Track(ctx, tracks[0].ID)
	if err != nil {
		return err
	}
	newAlbumID := fresh.AlbumID
	if newAlbumID != "" && newAlbumID != albumID {
		coversDir := libraryfs.CoversDir(s.dataDir)
		data, readErr := os.ReadFile(libraryfs.CoverPath(coversDir, albumID))
		if readErr == nil && len(data) > 0 {
			if err := libraryfs.SaveCover(coversDir, newAlbumID, data); err == nil {
				kind := oldKind
				if kind == "" {
					kind = store.CoverReal
				}
				_ = s.store.SetAlbumCoverKind(ctx, newAlbumID, kind)
			}
		}
	}
	_ = s.store.RefreshAlbumStats(ctx)
	_ = s.store.PruneEmptyAlbums(ctx)
	_ = s.store.PruneOrphanArtists(ctx)
	return nil
}

// MergeAlbums moves every track of the source albums into the target album by
// rewriting their album tags to the target's name, artist and year. The target
// album's cover is preserved and emptied source albums are pruned.
func (s *Service) MergeAlbums(ctx context.Context, targetID string, sourceIDs []string) (int, error) {
	if s == nil || s.store == nil {
		return 0, errors.New("曲库不可用")
	}
	targetID = strings.TrimSpace(targetID)
	target, err := s.store.Album(ctx, targetID)
	if err != nil {
		return 0, errors.New("目标专辑不存在")
	}
	seen := map[string]bool{targetID: true}
	var sources []store.Album
	for _, raw := range sourceIDs {
		sid := strings.TrimSpace(raw)
		if sid == "" || seen[sid] {
			continue
		}
		seen[sid] = true
		al, err := s.store.Album(ctx, sid)
		if err != nil {
			return 0, errors.New("待合并专辑不存在")
		}
		sources = append(sources, *al)
	}
	if len(sources) == 0 {
		return 0, errors.New("请选择至少两张专辑")
	}
	moved := 0
	for _, src := range sources {
		tracks, err := s.store.TracksByAlbum(ctx, src.ID)
		if err != nil {
			return moved, err
		}
		for _, t := range tracks {
			if err := s.UpdateMetadata(ctx, t.ID, t.Title, t.ArtistName,
				target.Name, target.Year, MetadataOptions{
					AlbumArtist: target.ArtistName, IncludeLocked: true,
				}); err != nil {
				return moved, fmt.Errorf("合并曲目 %s 失败: %w", t.Title, err)
			}
			moved++
		}
	}
	_ = s.store.RefreshAlbumStats(ctx)
	_ = s.store.PruneEmptyAlbums(ctx)
	_ = s.store.PruneOrphanArtists(ctx)
	return moved, nil
}
