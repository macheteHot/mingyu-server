package media

import "testing"

func TestAudioContentType(t *testing.T) {
	cases := map[string]string{
		"a.m4a":  "audio/mp4",
		"a.flac": "audio/flac",
		"a.wav":  "audio/wav",
		"a.opus": "audio/ogg",
		"a.aiff": "audio/aiff",
		"a.dsf":  "audio/dsf",
		"a.dff":  "audio/dff",
		"a.ape":  "audio/x-ape",
	}
	for name, want := range cases {
		if got, ok := AudioContentType(name); !ok || got != want {
			t.Errorf("AudioContentType(%q) = %q, %v; want %q, true", name, got, ok, want)
		}
	}
	for _, name := range []string{"a.jpg", "a.txt", "a"} {
		if _, ok := AudioContentType(name); ok {
			t.Errorf("AudioContentType(%q) reported audio", name)
		}
	}
}

func TestBrowserPlayable(t *testing.T) {
	for _, name := range []string{"a.m4a", "a.mp3", "a.flac", "a.wav", "a.opus"} {
		if !BrowserPlayable(name) {
			t.Errorf("BrowserPlayable(%q) = false", name)
		}
	}
	// track.Suffix is stored without the leading dot; stream handlers pass it
	// straight in.
	for _, suffix := range []string{"m4a", "mp3", "flac", "wav", "opus", "M4A"} {
		if !BrowserPlayable(suffix) {
			t.Errorf("BrowserPlayable(%q) = false", suffix)
		}
	}
	for _, name := range []string{"a.aiff", "a.dsf", "a.dff", "a.ape", "aiff", "dsf"} {
		if BrowserPlayable(name) {
			t.Errorf("BrowserPlayable(%q) = true", name)
		}
	}
}

func TestAudioContentTypeSuffix(t *testing.T) {
	if got, ok := AudioContentType("m4a"); !ok || got != "audio/mp4" {
		t.Errorf("AudioContentType(%q) = %q, %v; want %q, true", "m4a", got, ok, "audio/mp4")
	}
	if _, ok := AudioContentType("txt"); ok {
		t.Error("AudioContentType(\"txt\") reported audio")
	}
}

func TestIsImage(t *testing.T) {
	for _, name := range []string{"cover.jpg", "cover.jpeg", "cover.png", "cover.webp"} {
		if !IsImage(name) {
			t.Errorf("IsImage(%q) = false", name)
		}
	}
	for _, name := range []string{"a.m4a", "a.txt"} {
		if IsImage(name) {
			t.Errorf("IsImage(%q) = true", name)
		}
	}
}
