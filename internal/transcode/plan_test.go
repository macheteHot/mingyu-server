package transcode

import "testing"

func TestPlan(t *testing.T) {
	cases := []struct {
		name       string
		suffix     string
		codec      string
		sourceRate int
		format     string
		rate       string
		wantFormat string
		wantRate   int
		wantTrans  bool
	}{
		// A cap the source already meets: serve the original, no re-encode.
		{"m4a under cap", "m4a", "", 256, "mp3", "320", "mp3", 320, false},
		{"m4a no cap", "m4a", "", 96, "mp3", "", "mp3", 0, false},
		// The client wants a smaller stream.
		{"m4a over cap", "m4a", "", 256, "mp3", "128", "mp3", 128, true},
		// Lossless: the cap is a real target, not clamped to the source.
		{"flac to 320", "flac", "", 1000, "mp3", "320", "mp3", 320, true},
		// Lossy source below the request: the original already fits the cap.
		{"m4a 96 to 320", "m4a", "", 96, "flac", "320", "flac", 320, false},
		// ALAC inside an .m4a looks playable by extension only.
		{"alac in m4a", "m4a", "alac", 1000, "", "", "flac", 0, true},
		{"alac with cap", "m4a", "alac", 1000, "mp3", "128", "mp3", 128, true},
		// A lossy format no browser decodes is still transcoded, and never
		// above the source bitrate.
		{"wma 96 to 320", "wma", "", 96, "mp3", "320", "mp3", 96, true},
		{"mp3 same format", "mp3", "", 128, "mp3", "320", "mp3", 320, false},
		// No format request.
		{"playable no request", "m4a", "", 256, "", "", "", 0, false},
		{"dsd no request", "dsf", "", 2822, "", "", "flac", 0, true},
		{"dsd with cap", "dsf", "", 2822, "", "128", "mp3", 128, true},
		{"ape no request", "ape", "", 800, "", "", "flac", 0, true},
		{"raw", "m4a", "", 256, "raw", "", "raw", 0, false},
	}
	for _, tc := range cases {
		format, rate, transcode := Plan(tc.suffix, tc.codec, tc.sourceRate, tc.format, tc.rate)
		if format != tc.wantFormat || rate != tc.wantRate || transcode != tc.wantTrans {
			t.Errorf("%s: got (%q, %d, %v), want (%q, %d, %v)",
				tc.name, format, rate, transcode, tc.wantFormat, tc.wantRate, tc.wantTrans)
		}
	}
}
