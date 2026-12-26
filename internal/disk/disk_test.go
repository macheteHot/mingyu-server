package disk

import "testing"

func TestParseSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"", 0, true},
		{"0", 0, true},
		{"1024", 1024, true},
		{"2GB", 2 << 30, true},
		{"2GiB", 2 << 30, true},
		{"500MB", 500 << 20, true},
		{"1.5G", int64(1.5 * float64(1<<30)), true},
		{"1 TB", 1 << 40, true},
		{"nope", 0, false},
		{"-1GB", 0, false},
	}
	for _, c := range cases {
		got, err := ParseSize(c.in)
		if c.ok != (err == nil) {
			t.Errorf("ParseSize(%q) error = %v, want ok = %v", c.in, err, c.ok)
			continue
		}
		if err == nil && got != c.want {
			t.Errorf("ParseSize(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}
