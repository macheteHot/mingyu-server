package textutil

import "testing"

func TestArtistKey(t *testing.T) {
	want := ArtistKey("周杰伦 & 袁咏琳")
	for _, name := range []string{"袁詠琳、周杰倫", "周杰倫/袁詠琳", "袁咏琳 feat. 周杰伦", "袁咏琳，周杰伦", "周杰伦 & 袁咏琳 & 周杰伦"} {
		if ArtistKey(name) != want {
			t.Errorf("mismatch: %s", name)
		}
	}
	for _, name := range []string{"周杰伦", "周杰伦 & 蔡依林", "袁咏琳周杰伦", "周杰伦 & 袁咏琳 & 林俊杰"} {
		if ArtistKey(name) == want {
			t.Errorf("unexpected match: %s", name)
		}
	}
	if len(ArtistParts("AC/DC")) != 1 {
		t.Error("split a band name")
	}
}

func TestArtistPartsCredits(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"花粥/王勝娚", []string{"花粥", "王勝娚"}},
		{"云の泣、银临", []string{"云の泣", "银临"}},
		{"音阙诗听、王梓钰", []string{"音阙诗听", "王梓钰"}},
		{"袁咏琳 feat. 周杰伦", []string{"袁咏琳", "周杰伦"}},
		{"周杰伦 & 袁咏琳", []string{"周杰伦", "袁咏琳"}},
		{"Jay-Z/Linkin Park", []string{"Jay-Z", "Linkin Park"}},
		{"英雄联盟, Against the Current", []string{"英雄联盟", "Against the Current"}},
		{"Wake Me Up x After Hours", []string{"Wake Me Up", "After Hours"}},
		{"AC/DC", []string{"AC/DC"}},
		{"Simon & Garfunkel", []string{"Simon & Garfunkel"}},
		{"Earth, Wind & Fire", []string{"Earth, Wind & Fire"}},
		{"孙露 雷婷 张玮伽", []string{"孙露", "雷婷", "张玮伽"}},
		{"周杰伦 & 周杰伦", []string{"周杰伦"}},
		{"李宗盛 (Feat. 卢冠廷)", []string{"李宗盛", "卢冠廷"}},
		{"李宗盛 (Feat. 李剑青 白安)", []string{"李宗盛", "李剑青", "白安"}},
		{"罗志祥 (Feat. 黄渤 孙红雷 黄磊 王迅 张艺兴)", []string{"罗志祥", "黄渤", "孙红雷", "黄磊", "王迅", "张艺兴"}},
		{"蔡依林（Feat. 周杰伦）", []string{"蔡依林", "周杰伦"}},
		{"张洪量 + 莫文蔚", []string{"张洪量", "莫文蔚"}},
		{"周杰伦 [feat. 费玉清]", []string{"周杰伦", "费玉清"}},
	}
	for _, tc := range cases {
		got := ArtistParts(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("ArtistParts(%q) = %q, want %q", tc.in, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("ArtistParts(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
			}
		}
	}
}
