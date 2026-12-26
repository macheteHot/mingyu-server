package lyric

import "testing"

func TestNormalize(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		want   string
		synced bool
	}{
		{"plain", "line one\r\nline two\r\n", "line one\nline two\n", false},
		{"bom", "\ufeff[00:01.00]line", "[00:01.00]line\n", true},
		{"blank", "   \n\t", "", false},
	}
	for _, tc := range cases {
		got, synced := Normalize(tc.in)
		if got != tc.want || synced != tc.synced {
			t.Errorf("%s: Normalize(%q) = %q, %v; want %q, %v", tc.name, tc.in, got, synced, tc.want, tc.synced)
		}
	}
}

func TestLines(t *testing.T) {
	content := "[ti:七里香]\n[ar:周杰伦]\n[00:28.95]故事的小黄花\n[00:32.380][01:02.10]重复行\n[00:00.000] 作词 : 周杰伦\n"
	got := Lines(content)
	want := []Line{
		{Start: 0, Value: "作词 : 周杰伦"},
		{Start: 28950, Value: "故事的小黄花"},
		{Start: 32380, Value: "重复行"},
		{Start: 62100, Value: "重复行"},
	}
	if len(got) != len(want) {
		t.Fatalf("lines = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestLinesPlain(t *testing.T) {
	if lines := Lines("just text\n[ti:x]\n"); len(lines) != 0 {
		t.Fatalf("plain text produced lines: %+v", lines)
	}
	if line := PlainLine("  hello  "); line.Start != 0 || line.Value != "hello" {
		t.Fatalf("PlainLine = %+v", line)
	}
}

func TestDurationMatches(t *testing.T) {
	cases := []struct {
		track, provider int
		want            bool
	}{
		{200, 202, true},  // within the 2% tolerance
		{200, 197, true},  // within the 3s floor
		{200, 190, false}, // outside both
		{60, 64, false},   // 3s floor only
		{60, 62, true},
		{1000, 991, true}, // 10s cap still applies
		{1000, 985, false},
		{0, 100, false}, // unknown local duration cannot be verified
		{100, 0, false},
	}
	for _, tc := range cases {
		if got := durationMatches(tc.track, tc.provider); got != tc.want {
			t.Errorf("durationMatches(%d, %d) = %v, want %v", tc.track, tc.provider, got, tc.want)
		}
	}
}

func TestTitleAndArtistMatching(t *testing.T) {
	duet := Query{Artist: "周杰伦 & 袁咏琳"}
	if !artistMatches(duet, Result{Artist: "袁詠琳 / 周杰倫"}) || artistMatches(duet, Result{Artist: "周杰伦"}) {
		t.Fatal("duet credits must match regardless of order")
	}
	q := Query{Title: "七里香 (Live)", Artist: "周杰伦"}
	if !titleExact(q, Result{Title: "七里香"}) {
		t.Error("bracketed decoration should not defeat an exact title")
	}
	if titleExact(q, Result{Title: "七里香 2"}) {
		t.Error("a different title must not be exact")
	}
	if !titleMatches(q, Result{Title: "七里香(Live版)"}) {
		t.Error("containment should match")
	}
	if !artistMatches(q, Result{Artist: "周杰伦 / 方文山"}) {
		t.Error("artist containment should match")
	}
	if artistMatches(Query{Artist: "周杰伦"}, Result{Artist: "王俊凯"}) {
		t.Error("different artists must not match")
	}
	if got := normalizeText("Song (Remastered) - 2024!"); got != "song2024" {
		t.Fatalf("normalizeText = %q", got)
	}
}

func TestAddOffset(t *testing.T) {
	cases := []struct {
		name string
		in   string
		ms   int
		want string
		off  int64
	}{
		{"prepend", "[00:01.00]a\n", 250, "[offset:+250]\n[00:01.00]a\n", 250},
		{"accumulate", "[offset:+250]\n[00:01.00]a\n", -1000, "[offset:-750]\n[00:01.00]a\n", -750},
		{"keep metadata", "[ti:x]\n[offset:-100]\n[00:01.00]a\n", 100, "[ti:x]\n[00:01.00]a\n", 0},
		{"replace duplicates", "[offset:+100]\n[ti:x]\n[offset:+100]\n[00:01.00]a\n", 50, "[offset:+150]\n[ti:x]\n[00:01.00]a\n", 150},
		{"zero unchanged", "[00:01.00]a\n", 0, "[00:01.00]a\n", 0},
	}
	for _, tc := range cases {
		got := AddOffset(tc.in, tc.ms)
		if got != tc.want || OffsetMs(got) != tc.off {
			t.Errorf("%s: AddOffset(%q, %d) = %q (offset %d), want %q (offset %d)",
				tc.name, tc.in, tc.ms, got, OffsetMs(got), tc.want, tc.off)
		}
	}
}

func TestShiftLRC(t *testing.T) {
	cases := []struct {
		name string
		in   string
		ms   int
		want string
	}{
		{"earlier", "[00:01.00]a\n[00:02.50]b\n", -1000, "[00:00.00]a\n[00:01.50]b\n"},
		{"later", "[00:01.00]a\n", 4000, "[00:05.00]a\n"},
		{"clamp", "[00:00.50]a\n", -2000, "[00:00.00]a\n"},
		{"centis", "[00:17.62]a\n", -4000, "[00:13.62]a\n"},
		{"multi", "[00:10.00][00:20.00]a\n", 500, "[00:10.50][00:20.50]a\n"},
		{"metadata", "[ti:歌名]\n[00:03.000]a\n", -500, "[ti:歌名]\n[00:02.50]a\n"},
		{"zero", "[00:01.00]a\n", 0, "[00:01.00]a\n"},
	}
	for _, tc := range cases {
		if got := ShiftLRC(tc.in, tc.ms); got != tc.want {
			t.Errorf("%s: ShiftLRC(%q, %d) = %q, want %q", tc.name, tc.in, tc.ms, got, tc.want)
		}
	}
}
