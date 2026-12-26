package textutil

import "testing"

func TestFirstLine(t *testing.T) {
	cases := []struct {
		name  string
		parts []string
		want  string
	}{
		{"blank first part", []string{"  \n", "second"}, "second"},
		{"first non-empty line", []string{"\n\n  hello  \nworld"}, "hello"},
		{"empty", nil, ""},
	}
	for _, tc := range cases {
		if got := FirstLine(tc.parts...); got != tc.want {
			t.Errorf("%s: FirstLine = %q, want %q", tc.name, got, tc.want)
		}
	}
}
