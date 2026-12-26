package lyric

import (
	"strings"
	"testing"
)

func TestParseTTMLInput(t *testing.T) {
	raw := `<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xml:lang="en">
  <body><div>
    <p begin="00:00:01.000" end="00:00:04.000">We're no strangers to love</p>
    <p begin="00:00:05.000"><span begin="00:00:05.000">You </span><span>know the rules</span></p>
    <p begin="00:00:09.000">Never gonna give you up<br/>Never gonna let you down</p>
  </div></body>
</tt>`
	parsed, err := ParseInput(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Format != "ttml" || !parsed.Synced {
		t.Fatalf("parsed = %+v", parsed)
	}
	for _, want := range []string{
		"[00:01.000]We're no strangers to love",
		"[00:05.000]You know the rules",
		"[00:09.000]Never gonna give you up",
		"[00:09.000]Never gonna let you down",
	} {
		if !strings.Contains(parsed.LRC, want) {
			t.Errorf("LRC missing %q:\n%s", want, parsed.LRC)
		}
	}
}

func TestParseTTMLTranslationLayer(t *testing.T) {
	raw := `<tt xmlns="http://www.w3.org/ns/ttml"><body>
		<div xml:lang="en">
			<p begin="00:01.000">Hello</p>
			<p begin="00:03.000">World</p>
		</div>
		<div xml:lang="zh">
			<p begin="00:01.000">你好</p>
			<p begin="00:03.000">世界</p>
		</div>
	</body></tt>`
	parsed, err := ParseInput(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := "[00:01.000]Hello\n[00:01.000]你好\n[00:03.000]World\n[00:03.000]世界\n"
	if parsed.LRC != want {
		t.Fatalf("LRC =\n%q\nwant\n%q", parsed.LRC, want)
	}
	main, translation, synced := SplitLayers(parsed.LRC)
	if !synced || len(main) != 2 || len(translation) != 2 {
		t.Fatalf("layers = %+v / %+v", main, translation)
	}
	if main[0].Value != "Hello" || translation[1].Value != "世界" {
		t.Fatalf("layers = %+v / %+v", main, translation)
	}
}

func TestParseTTMLChineseOnly(t *testing.T) {
	raw := `<tt xmlns="http://www.w3.org/ns/ttml"><body><div xml:lang="zh-CN">
		<p begin="00:01.000">窗外麻雀</p><p begin="00:02.000">在电线杆上多嘴</p>
	</div></body></tt>`
	parsed, err := ParseInput(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	main, translation, _ := SplitLayers(parsed.LRC)
	if len(main) != 2 || translation != nil {
		t.Fatalf("main=%+v translation=%+v", main, translation)
	}
}

func TestParseTTMLInvalid(t *testing.T) {
	if _, err := ParseInputWithSuffix(".ttml", "not xml at all"); err == nil {
		t.Fatal("expected an error for a .ttml file that is not TTML")
	}
}

func TestParseTTMLTime(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"00:01.000", 1000, true},
		{"01:02.500", 62500, true},
		{"1:02:03.500", 3723500, true},
		{"00:00:01:15", 1500, true}, // 15 frames at 30fps
		{"12.5s", 12500, true},
		{"250ms", 250, true},
		{"3h", 10800000, true},
		{"2.5", 2500, true},
		{"", 0, false},
		{"abc", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseTTMLTime(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseTTMLTime(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
