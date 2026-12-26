package lyric

import (
	"strings"
	"testing"
)

const lyricsfileSample = `version: '1.0'

metadata:
  title: 'Sample Track'
  artist: 'Test Artist'
  language: 'eng'
  offset_ms: -100

lines:
  - text: "We're no strangers to love"
    start_ms: 18800
    end_ms: 22800
  - text: "You know the rules and so do I"
    start_ms: 22801
`

func TestParseLyricsfileLines(t *testing.T) {
	parsed, err := ParseInput(lyricsfileSample)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Format != "yaml" || !parsed.Synced || parsed.Lang != "eng" {
		t.Fatalf("parsed = %+v", parsed)
	}
	if !strings.Contains(parsed.LRC, "[00:18.800]We're no strangers to love") {
		t.Fatalf("LRC =\n%s", parsed.LRC)
	}
	main, translation, synced := SplitLayers(parsed.LRC)
	if !synced || len(main) != 2 || translation != nil {
		t.Fatalf("layers = %+v / %+v", main, translation)
	}
}

func TestParseLyricsfilePlain(t *testing.T) {
	raw := `version: '1.0'
metadata:
  title: 'Plain Track'
  artist: 'Plain Artist'
plain: |
  First line
  Second line
`
	parsed, err := ParseInput(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Synced {
		t.Fatal("plain lyrics must not be marked synced")
	}
	if strings.TrimSpace(parsed.LRC) != "First line\nSecond line" {
		t.Fatalf("LRC = %q", parsed.LRC)
	}
}

func TestParseLyricsfileRequiresVersion(t *testing.T) {
	raw := "metadata:\n  title: 'Close'\nlines:\n  - text: hello\n    start_ms: 1000\n"
	if _, err := ParseInputWithSuffix(".yaml", raw); err == nil {
		t.Fatal("expected a missing-version error")
	}
}

func TestParseLyricsfileInvalidYAML(t *testing.T) {
	if _, err := ParseInputWithSuffix(".yml", "version: '1.0'\nlines: ["); err == nil {
		t.Fatal("expected a YAML syntax error")
	}
}

func TestParseInputFormats(t *testing.T) {
	lrc := "[00:01.00]line one\n[00:02.00]line two\n"
	parsed, err := ParseInput(lrc)
	if err != nil || parsed.Format != "lrc" || !parsed.Synced || parsed.LRC != lrc {
		t.Fatalf("lrc parse = %+v, %v", parsed, err)
	}

	plain, err := ParseInput("just some words\nand more words\n")
	if err != nil || plain.Format != "plain" || plain.Synced {
		t.Fatalf("plain parse = %+v, %v", plain, err)
	}

	if _, err := ParseInput("   "); err == nil {
		t.Fatal("expected an error for empty content")
	}
}

func TestParseGBKLRC(t *testing.T) {
	// GBK bytes for "[00:01.00]周杰伦" without the timestamp ASCII.
	raw := "[00:01.00]" + string([]byte{0xD6, 0xDC, 0xBD, 0xDC, 0xC2, 0xD7})
	parsed, err := ParseInput(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !strings.Contains(parsed.LRC, "周杰伦") {
		t.Fatalf("GBK LRC = %q", parsed.LRC)
	}
}
