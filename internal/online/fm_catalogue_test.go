package online

import (
	"testing"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestFMCatalogueMatchesLocalTitleWithTrailingAnnotation(t *testing.T) {
	song := store.FMSong{
		ID:     "so-p-test",
		Title:  "光年之外 (电影《太空旅客》主题曲)",
		Artist: "G.E.M.邓紫棋",
		Source: "local",
	}
	c := fmCatalogue{"gem邓紫棋": {song}}

	got, kind := c.match(ai.Recommendation{Artist: "G.E.M.邓紫棋", Title: "光年之外"})
	if got.ID != song.ID || kind != "本地标准化命中" {
		t.Fatalf("match = %q (%s), want local normalized hit %q", got.ID, kind, song.ID)
	}
}

func TestFMCatalogueIgnoresGeneralTrailingAnnotationsButNotVersions(t *testing.T) {
	base := store.FMSong{ID: "base", Title: "难渡（电视剧《测试》插曲）", Artist: "等什么君", Source: "local"}
	live := store.FMSong{ID: "live", Title: "难渡 (Live)", Artist: "等什么君", Source: "local"}
	c := fmCatalogue{"等什么君": {live, base}}

	got, kind := c.match(ai.Recommendation{Artist: "等什么君", Title: "难渡"})
	if got.ID != base.ID || kind != "本地标准化命中" {
		t.Fatalf("match = %q (%s), want local normalized hit %q", got.ID, kind, base.ID)
	}
	if got, _ := (fmCatalogue{"等什么君": {live}}).match(ai.Recommendation{Artist: "等什么君", Title: "难渡"}); got.ID != "" {
		t.Fatalf("live version falsely matched: %+v", got)
	}
	longLive := store.FMSong{ID: "long-live", Title: "漫长的季节 (Live)", Artist: "等什么君", Source: "local"}
	if got, _ := (fmCatalogue{"等什么君": {longLive}}).match(ai.Recommendation{Artist: "等什么君", Title: "漫长的季节"}); got.ID != "" {
		t.Fatalf("long live version falsely matched: %+v", got)
	}
}

func TestFMTitleBaseIsStructural(t *testing.T) {
	cases := map[string]string{
		"光年之外 (电影《太空旅客》主题曲)":      "光年之外",
		"难渡（某作品说明）":               "难渡",
		"难渡 [Remastered] (Bonus)": "难渡",
		"(只有括号)":                  "(只有括号)",
		"未闭合 (说明":                 "未闭合 (说明",
	}
	for input, want := range cases {
		if got := fmTitleBase(input); got != want {
			t.Errorf("fmTitleBase(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestFMCatalogueMatchesAnyCreditedArtist(t *testing.T) {
	song := store.FMSong{
		ID:     "duet",
		Title:  "盗将行 (电影推广曲)",
		Artist: "花粥",
		Source: "local",
	}
	c := fmCatalogue{}
	for _, key := range fmArtistKeys("花粥 & 马雨阳") {
		c[key] = nil
	}
	c["花粥"] = []store.FMSong{song}

	got, kind := c.match(ai.Recommendation{Artist: "马雨阳 & 花粥", Title: "盗将行"})
	if got.ID != song.ID || kind != "本地标准化命中" {
		t.Fatalf("match = %q (%s), want local hit %q", got.ID, kind, song.ID)
	}
}

func TestFMCreditFuzzyAndMultiArtist(t *testing.T) {
	cases := []struct {
		name   string
		hit    Track
		artist string
		title  string
		want   bool
	}{
		{"decorated local", Track{Source: "local", Title: "光年之外 (电影《太空旅客》主题曲)", Uploader: "G.E.M.邓紫棋"}, "G.E.M.邓紫棋", "光年之外", true},
		{"trailing mv", Track{Source: "bilibili", Title: "G.E.M.邓紫棋 - 光年之外MV. 1080P", Uploader: "PearlGEM"}, "G.E.M.邓紫棋", "光年之外", true},
		{"movie title", Track{Source: "youtube", Title: "光年之外 (電影 《Passengers》 中文主題曲)", Uploader: "GEM鄧紫棋"}, "G.E.M.邓紫棋", "光年之外", true},
		{"lyrics suffix", Track{Source: "youtube", Title: "Fall Out Boy - Centuries (Lyrics)", Uploader: "Rock Universe"}, "Fall Out Boy", "centuries", true},
		{"live rejected", Track{Source: "youtube", Title: "Fall Out Boy - 'Centuries' LIVE 2024", Uploader: "Fall Out Boy Obsession BR"}, "Fall Out Boy", "centuries", false},
		{"any duet artist", Track{Source: "bilibili", Title: "盗将行", Uploader: "花粥"}, "花粥 & 马雨阳", "盗将行", true},
		{"alias in uploader", Track{Source: "youtube", Title: "难渡", Uploader: "等什么君(邓寓君)"}, "等什么君", "难渡", true},
		{"short title not substring", Track{Source: "bilibili", Title: "爱情", Uploader: "某歌手"}, "某歌手", "爱", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := fmMatches(c.hit, c.artist, c.title); got != c.want {
				t.Fatalf("fmMatches = %v, want %v", got, c.want)
			}
		})
	}
}
