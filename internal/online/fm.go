package online

import (
	"context"
	"math/rand/v2"
	"sort"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

const fmSize = 30

// First access never waits on a model or a remote search.
func (s *Service) FM(ctx context.Context, uid string) (store.FMMix, error) {
	user, err := s.store.UserByID(ctx, uid)
	if err != nil {
		return store.FMMix{}, err
	}
	m, err := s.store.FMMix(ctx, uid)
	if err != nil {
		return m, err
	}
	// Disabling AI recommendations must drop any existing AI batch immediately.
	if !user.AIRecommendationEnabled && (m.Discover || (len(m.Batches) > 0 && m.Batches[0].HasLog)) {
		if err = s.store.ResetFM(ctx, uid, false); err != nil {
			return m, err
		}
		m, err = s.store.FMMix(ctx, uid)
		if err != nil {
			return m, err
		}
	}
	if len(m.Batches) > 0 {
		s.cacheFMBatch(ctx, user, m)
		return m, nil
	}
	if err = s.buildFM(ctx, uid, m); err != nil {
		return m, err
	}
	m, err = s.store.FMMix(ctx, uid)
	if err == nil {
		s.cacheFMBatch(ctx, user, m)
	}
	return m, err
}

func (s *Service) FMRunning(uid string) bool { _, ok := s.fmRunning.Load(uid); return ok }

func (s *Service) RefreshFM(ctx context.Context, uid string) bool {
	if _, running := s.fmRunning.LoadOrStore(uid, true); running {
		return false
	}
	go func() {
		defer s.fmRunning.Delete(uid)
		select {
		case s.fmSlot <- struct{}{}:
			defer func() { <-s.fmSlot }()
		case <-ctx.Done():
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
		defer cancel()
		m, err := s.store.FMMix(ctx, uid)
		if err == nil {
			err = s.buildFM(ctx, uid, m)
		}
		if err != nil {
			s.log.Warn("FM refresh failed", "user", uid, "err", err)
		}
	}()
	return true
}

// Refresh once per local day after 06:00, including a catch-up after downtime.
func (s *Service) RunFM(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		now := time.Now()
		cut := time.Date(now.Year(), now.Month(), now.Day(), 6, 0, 0, 0, now.Location())
		if now.Before(cut) {
			cut = cut.AddDate(0, 0, -1)
		}
		users, err := s.store.Users(ctx)
		if err != nil {
			s.log.Warn("FM list users", "err", err)
		}
		for _, u := range users {
			m, err := s.store.FMMix(ctx, u.ID)
			if err != nil {
				continue
			}
			// Let the first access create the initial mix. In particular, don't
			// freeze an empty list while the startup scan is still running.
			if len(m.Batches) == 0 || m.Batches[0].Changed >= cut.UTC().Format(time.RFC3339) {
				continue
			}
			// Regenerating from unchanged seeds would only produce the same
			// recommendations, so wait until the user has listened or starred
			// something since the current batch was built.
			active, err := s.store.FMHasActivitySince(ctx, u.ID, m.Batches[0].Changed)
			if err != nil {
				s.log.Warn("FM activity check failed", "user", u.ID, "err", err)
				continue
			}
			if !active {
				continue
			}
			s.RefreshFM(ctx, u.ID)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func fmText(v string) string { return textutil.MusicKey(v) }

func fmKey(artist, title string) string { return textutil.ArtistKey(artist) + "/" + fmText(title) }

func fmLocal(t store.Track) store.FMSong {
	return store.FMSong{ID: t.ID, Title: t.Title, Artist: t.ArtistName, Source: "local", Duration: int(t.Duration + 0.5)}
}

func (s *Service) buildFM(ctx context.Context, uid string, m store.FMMix) error {
	started := time.Now()
	user, err := s.store.UserByID(ctx, uid)
	if err != nil {
		return err
	}
	aiAllowed := user.AIRecommendationEnabled
	discover := m.Discover && aiAllowed
	seeds, err := s.store.FMSeeds(ctx, uid)
	if err != nil {
		return err
	}
	heard := map[string]bool{}
	seedScores := map[string]int{}
	artists := map[string]int{}
	for _, t := range seeds {
		key := fmKey(t.Artist, t.Title)
		heard[key] = true
		weight := max(t.PlayCount, 1) * 10
		if t.ListenRatio > 0 {
			ratio := min(t.ListenRatio, 1.0)
			weight = int(float64(weight) * (0.5 + 0.5*ratio))
		}
		if t.CompletedPlays > 0 {
			weight += t.CompletedPlays * 2
		}
		if t.Starred {
			weight += 20
		}
		seedScores[key] = weight
		if t.Artist != "" {
			artists[textutil.ArtistKey(t.Artist)] += weight
		}
	}
	batch := store.FMBatch{Songs: []store.FMSong{}, Note: "本地推荐"}
	if m.Discover && !aiAllowed {
		batch.Note = "管理员未开启 AI 推荐，使用本地推荐"
	}
	used := map[string]bool{}
	add := func(t store.FMSong) {
		k := fmKey(t.Artist, t.Title)
		if t.ID == "" || used[t.ID] || used[k] || len(batch.Songs) >= fmSize {
			return
		}
		used[t.ID], used[k] = true, true
		batch.Songs = append(batch.Songs, t)
	}
	if discover {
		switch {
		case len(seeds) == 0:
			batch.Note = "暂无播放或收藏记录，使用本地推荐"
		case s.ai == nil || !s.ai.Enabled(ctx) || !s.Enabled():
			batch.Note = "模型或音源未启用，使用本地推荐"
		default:
			batch.Note = "未匹配到新歌，使用本地推荐"
			remote, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			batch.Log = &store.FMLog{Matches: []store.FMMatch{}}
			recs, e := s.ai.Recommend(remote, seeds, batch.Log)
			if e != nil {
				batch.Log.Error = "模型请求失败"
				if batch.Log.Response != "" {
					batch.Log.Error = "模型回复格式错误或无候选歌曲"
				}
				batch.Note = batch.Log.Error + "，使用本地推荐"
				s.log.Warn("FM recommendation failed", "reason", batch.Log.Error)
			}
			catalogue, err := s.fmCatalogue(ctx, recs)
			if err != nil {
				return err
			}
			seen := map[string]bool{}
			var reviews []ai.ReviewGroup
			for _, rec := range recs {
				match := store.FMMatch{Artist: rec.Artist, Title: rec.Title}
				k := fmKey(rec.Artist, rec.Title)
				switch {
				case seen[k] || used[k]:
					match.Result = "本批重复"
				case len(batch.Songs) >= fmSize:
					match.Result = "歌单已满（30 首）"
				default:
					t, kind := catalogue.match(rec)
					if t.ID == "" {
						t, kind = s.fmFuzzyLocal(remote, rec)
					}
					if t.ID == "" && remote.Err() == nil {
						var options []ai.Recording
						t, options = s.fmOnlineMatch(remote, uid, rec, &match)
						if len(options) > 0 {
							reviews = append(reviews, ai.ReviewGroup{Recommendation: rec, Index: len(batch.Log.Matches) + 1, Candidates: options})
						}
						kind = "音源命中"
						if t.Source == "local" {
							kind = "音源 ID 命中曲库"
						}
					}
					if t.Source == "local" {
						match.LocalArtist, match.LocalTitle = t.Artist, t.Title
					}
					switch {
					case t.ID == "" && remote.Err() != nil:
						match.Result = "搜索超时"
					case t.ID == "":
						if match.Result == "" {
							match.Result = "未匹配"
						}
					case used[t.ID] || used[fmKey(t.Artist, t.Title)]:
						match.Result = "本批重复"
					default:
						add(t)
						match.Result = kind
						match.Source = t.Source
					}
				}
				seen[k] = true
				batch.Log.Matches = append(batch.Log.Matches, match)
			}
			cancel()
			s.reviewRecordings(ctx, reviews, &batch, used, add)
			if len(batch.Songs) > 0 {
				batch.Note = "AI 推荐"
			}
		}
	}
	selected := len(batch.Songs)
	local, err := s.store.RandomTracks(ctx, 300)
	if err != nil {
		return err
	}
	// Prefer tracks from artists/works with stronger listening engagement, then
	// unseen music before familiar tracks.
	trackScore := func(t store.Track) int {
		score := artists[textutil.ArtistKey(t.ArtistName)]
		if seed, ok := seedScores[fmKey(t.ArtistName, t.Title)]; ok {
			score += seed
		}
		return score
	}
	sort.SliceStable(local, func(i, j int) bool { return trackScore(local[i]) > trackScore(local[j]) })
	for pass := 0; pass < 2; pass++ {
		for _, t := range local {
			if len(batch.Songs) >= fmSize {
				break
			}
			key := fmKey(t.ArtistName, t.Title)
			if pass == 0 && heard[key] {
				continue
			}
			if t.FilePath != "" {
				add(fmLocal(t))
			}
		}
	}
	rand.Shuffle(len(batch.Songs), func(i, j int) { batch.Songs[i], batch.Songs[j] = batch.Songs[j], batch.Songs[i] })
	if batch.Log != nil {
		batch.Log.Filler = len(batch.Songs) - selected
		batch.Log.ElapsedMS = time.Since(started).Milliseconds()
	}
	if discover && len(batch.Songs) == 0 && len(m.Batches) > 0 && len(m.Batches[0].Songs) > 0 {
		batch.Songs = m.Batches[0].Songs
		batch.Note = "暂无新推荐，保留上一批歌曲"
	}
	return s.store.PublishFM(ctx, uid, m, batch)
}

func (s *Service) fmOnlineMatch(ctx context.Context, uid string, rec ai.Recommendation, match *store.FMMatch) (store.FMSong, []ai.Recording) {
	artist, title := strings.TrimSpace(rec.Artist), fmText(rec.Title)
	if artist == "" || title == "" || len(artist)+len(rec.Title) > 400 {
		return store.FMSong{}, nil
	}
	query := strings.Join(textutil.ArtistParts(artist), " ") + " " + rec.Title
	// Treat model output as search text only. Collect ambiguous recordings
	// for one batch review after searching, never one model request per song.
	select {
	case <-ctx.Done():
		return store.FMSong{}, nil
	case <-time.After(2 * time.Second):
	}
	hits, _ := s.searchCandidates(ctx, query, "all", uid, false)
	var options []ai.Recording
	var rejected []store.FMRecording
	for _, hit := range fmRecordings(hits, artist, title) {
		if hit.Source == "local" {
			return store.FMSong{ID: hit.ID, Source: "local", Title: hit.Title, Artist: hit.Uploader, Duration: hit.Duration}, nil
		}
		src := s.sourceByPrefix(hit.Prefix)
		if src == nil || !src.Validate(hit.ID) || src.Def().LinkOnly {
			continue
		}
		evidence := store.FMRecording{Title: hit.Title, Uploader: hit.Uploader, Duration: hit.Duration, URL: src.PageURL(hit.ID)}
		if reason := fmTrustedCredit(hit, artist); reason != "" && fmMatches(hit, artist, title) {
			if !s.fmPlayable(ctx, hit.Key()) {
				rejected = append(rejected, evidence)
				continue
			}
			t := s.reserveRecording(ctx, rec, hit.Key(), hit.Duration)
			if t.ID == "" {
				continue
			}
			evidence.Selected = true
			match.Recordings = []store.FMRecording{evidence}
			match.Reason = reason
			return t, nil
		}
		if len(options) < 3 {
			options = append(options, ai.Recording{Key: hit.Key(), Title: clampRunes(hit.Title, 160), Uploader: clampRunes(hit.Uploader, 80), Duration: hit.Duration, Description: clampRunes(hit.Description, 200)})
			match.Recordings = append(match.Recordings, evidence)
		}
	}
	if len(options) == 0 && len(rejected) > 0 {
		match.Recordings = rejected
		match.Result = "内容不可播放"
	}
	return store.FMSong{}, options
}

// fmPlayable verifies that the source still has usable metadata before a track
// is exposed as a recommendation. Unavailable entries sometimes remain in
// search results, and a recommendation nobody can play is worse than skipping it.
func (s *Service) fmPlayable(ctx context.Context, key string) bool {
	prefix, id, ok := strings.Cut(key, ":")
	if !ok || id == "" {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := s.Meta(probeCtx, prefix, id); err != nil {
		s.log.Warn("FM candidate unavailable", "source", prefix, "id", id, "err", textutil.FirstLine(err.Error()))
		return false
	}
	return true
}

func fmTrustedCredit(hit Track, artist string) string {
	uploader := strings.TrimSpace(hit.Uploader)
	for _, credit := range []string{uploader, strings.TrimSpace(strings.TrimSuffix(strings.ToLower(uploader), " official")), strings.TrimSpace(strings.TrimSuffix(strings.ToLower(uploader), " - topic"))} {
		if fmArtistMatch(artist, credit) {
			return "歌名匹配，来源艺人与歌手同名"
		}
	}
	return ""
}

func (s *Service) reserveRecording(ctx context.Context, rec ai.Recommendation, key string, duration int) store.FMSong {
	prefix, id, ok := strings.Cut(key, ":")
	src := s.sourceByPrefix(prefix)
	if !ok || src == nil || !src.Validate(id) || src.Def().LinkOnly {
		return store.FMSong{}
	}
	pt, err := s.store.EnsurePluginTrack(ctx, src.Def().Name, prefix, id, rec.Title, rec.Artist, duration)
	if err != nil {
		return store.FMSong{}
	}
	return store.FMSong{
		ID: pt.ID, Source: pt.Source, Prefix: pt.Prefix, RemoteID: pt.RemoteID,
		Title: pt.Title, Artist: pt.Artist, Duration: pt.Duration,
	}
}

func (s *Service) reviewRecordings(ctx context.Context, groups []ai.ReviewGroup, batch *store.FMBatch, used map[string]bool, add func(store.FMSong)) {
	if len(groups) == 0 {
		return
	}
	if len(batch.Songs) >= fmSize {
		for _, g := range groups {
			batch.Log.Matches[g.Index-1].Result = "歌单已满，未复核"
		}
		return
	}
	reviewCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	decisions := s.ai.ReviewFM(reviewCtx, groups, batch.Log)
	for _, g := range groups {
		m := &batch.Log.Matches[g.Index-1]
		d, ok := decisions[g.Index]
		if !ok {
			m.Result = "复核无有效结果"
			continue
		}
		m.Reason = d.Reason
		if d.Key == "" {
			m.Result = "AI 未确认原唱"
			continue
		}
		if len(batch.Songs) >= fmSize {
			m.Result = "歌单已满（30 首）"
			continue
		}
		for i, option := range g.Candidates {
			if option.Key != d.Key {
				continue
			}
			if !s.fmPlayable(ctx, option.Key) {
				m.Result = "内容不可播放"
				break
			}
			t := s.reserveRecording(ctx, g.Recommendation, option.Key, option.Duration)
			switch {
			case t.ID == "":
				m.Result = "音源不可用"
			case used[t.ID] || used[fmKey(t.Artist, t.Title)]:
				m.Result = "本批重复"
			default:
				add(t)
				m.Result = "AI 复核通过"
				m.Source = t.Source
				m.Recordings[i].Selected = true
			}
			break
		}
	}
}

func fmRecordings(hits []Track, artist, title string) []Track {
	var local, others []Track
	for _, hit := range hits {
		if hit.Prefix == HintPrefix || hit.Duration <= 0 || fmExcludedVersion(hit, title) {
			continue
		}
		if !fmCreditMatches(hit, artist, title) {
			// Bilingual label uploads may include a full translated credit in
			// parentheses. Require every performer and send only for review.
			if hit.Source == "local" || !strings.Contains(artist, "&") || !fmDuetMention(hit.Title, artist, title) {
				continue
			}
			others = append(others, hit)
			continue
		}
		if hit.Source == "local" {
			local = append(local, hit)
		} else {
			others = append(others, hit)
		}
	}
	return append(local, others...)
}

func fmDuetMention(raw, artist, title string) bool {
	full := fmText(raw)
	if fmFuzzyTitleMatch(full, title) || strings.Contains(full, title) {
		return true
	}
	for _, name := range textutil.ArtistParts(artist) {
		if key := textutil.MusicKey(name); key != "" && strings.Contains(full, key) {
			return true
		}
	}
	return false
}

// A substring on its own is ambiguous for short titles (e.g. 爱 vs 爱情).
// Allow a combined artist/title and common source decorations, but never
// present an unrelated first hit as the song the model suggested.
func fmMatches(hit Track, artist, title string) bool {
	return !fmExcludedVersion(hit, title) && fmCreditMatches(hit, artist, title)
}

func fmExcludedTitleVersion(rawTitle, title string) bool {
	raw := strings.ToLower(textutil.Simplify(rawTitle))
	for _, version := range []string{"翻唱", "翻弹", "翻自", "原唱：", "原唱:", "现场", "串烧", "伴奏", "cover", "remix", "karaoke", "(live", "[live", " live "} {
		if strings.Contains(raw, version) && !strings.Contains(title, version) {
			return true
		}
	}
	return false
}

func fmExcludedVersion(hit Track, title string) bool {
	if fmExcludedTitleVersion(hit.Title, title) {
		return true
	}
	if hit.Source != "local" {
		desc := strings.ToLower(textutil.Simplify(clampRunes(hit.Description, 300)))
		for _, marker := range []string{"翻唱", "翻自", "(cover)", "cover by ", "cover of ", "#cover"} {
			if strings.Contains(desc, marker) {
				return true
			}
		}
	}
	return false
}

func fmCreditMatches(hit Track, artist, title string) bool {
	credit, name := Cleanup(CleanTitle(hit.Title), hit.Uploader)
	if !fmArtistMatch(artist, credit) && !fmArtistMatch(artist, hit.Uploader) && !fmArtistMention(hit.Title, artist) {
		return false
	}
	full := fmText(hit.Title)
	nameKey := fmText(fmTitleBase(name))
	baseTitle := fmText(fmTitleBase(title))
	if fmFuzzyTitleMatch(nameKey, title) || fmFuzzyTitleMatch(full, title) || fmFuzzyTitleMatch(full, baseTitle) {
		return true
	}
	return false
}

func fmFuzzyTitleMatch(candidate, wanted string) bool {
	if candidate == "" || wanted == "" {
		return false
	}
	if candidate == wanted || fmTypo(candidate, wanted) {
		return true
	}
	short, long := []rune(candidate), []rune(wanted)
	if len(short) > len(long) {
		short, long = long, short
	}
	return len(short) >= 2 && strings.Contains(string(long), string(short))
}

func fmArtistMatch(a, b string) bool {
	left, right := fmArtistNameKeys(a), fmArtistNameKeys(b)
	for key := range left {
		if right[key] {
			return true
		}
	}
	return false
}

func fmArtistMention(text, artist string) bool {
	full := fmText(text)
	for key := range fmArtistNameKeys(artist) {
		if key != "" && strings.Contains(full, key) {
			return true
		}
	}
	return false
}

func fmArtistNameKeys(credit string) map[string]bool {
	out := map[string]bool{}
	add := func(value string) {
		if key := textutil.MusicKey(value); key != "" {
			out[key] = true
		}
	}
	for _, part := range textutil.ArtistParts(credit) {
		add(part)
		base := fmTitleBase(part)
		if base != part {
			add(base)
		}
		if i := strings.IndexAny(part, "（("); i > 0 {
			if j := strings.LastIndexAny(part, "）)"); j > i {
				add(part[i+1 : j])
			}
		}
	}
	return out
}
