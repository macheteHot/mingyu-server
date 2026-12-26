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
