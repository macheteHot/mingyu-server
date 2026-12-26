package textutil

import "testing"

func TestSimplify(t *testing.T) {
	cases := map[string]string{
		"千千闕歌":  "千千阙歌",
		"陳慧嫻":   "陈慧娴",
		"周杰倫":   "周杰伦",
		"七里香":   "七里香",
		"Hello": "Hello",
		"":      "",
	}
	for in, want := range cases {
		if got := Simplify(in); got != want {
			t.Errorf("Simplify(%q) = %q, want %q", in, got, want)
		}
	}
}
