package textutil

import "testing"

func TestTraditional(t *testing.T) {
	cases := map[string]string{
		"想你想断肠": "想你想斷腸",
		"爱的理想":  "愛的理想",
		"周杰伦":   "周杰倫",
		"Hello": "Hello",
	}
	for in, want := range cases {
		if got := Traditional(in); got != want {
			t.Errorf("Traditional(%q) = %q, want %q", in, got, want)
		}
	}
}
