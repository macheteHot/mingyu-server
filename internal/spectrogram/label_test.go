package spectrogram

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestMetadataKeyChangesWithSongInfo(t *testing.T) {
	base := Metadata{Title: "Song", Artist: "Artist", Album: "Album"}
	if base.key() == "" || len(base.key()) != 12 {
		t.Fatalf("unexpected key %q", base.key())
	}
	variants := []Metadata{
		{Title: "Song 2", Artist: "Artist", Album: "Album"},
		{Title: "Song", Artist: "Artist 2", Album: "Album"},
		{Title: "Song", Artist: "Artist", Album: "Album 2"},
		{Title: "Song", Artist: "Artist", Album: "Album", CoverVersion: "cover-v2"},
		{Title: "Song", Artist: "Artist", Album: "Album", Audio: AudioInfo{SampleRate: 96000}},
		{Title: "Song", Artist: "Artist", Album: "Album", Audio: AudioInfo{QualityVerdict: "genuine"}},
	}
	for _, v := range variants {
		if v.key() == base.key() {
			t.Fatalf("metadata change did not change cache key: %+v", v)
		}
	}
}

func TestAnnotateSpectrogramAddsHeader(t *testing.T) {
	var buf bytes.Buffer
	src := image.NewRGBA(image.Rect(0, 0, 1682, 778))
	for i := range src.Pix {
		if i%4 == 3 {
			src.Pix[i] = 255
		}
	}
	src.Set(10, 10, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	meta := Metadata{Title: "晴天", Artist: "周杰伦", Album: "叶惠美"}
	if annotateSpectrogram(buf.Bytes(), Metadata{}) == nil {
		t.Fatal("empty metadata returned nil")
	}
	if bytes.Equal(annotateSpectrogram(buf.Bytes(), Metadata{}), buf.Bytes()) != true {
		t.Fatal("empty metadata should leave image unchanged")
	}
	if loadLabelFont() == nil {
		t.Skip("no CJK-capable system font available")
	}
	out := annotateSpectrogram(buf.Bytes(), meta)
	if bytes.Equal(out, buf.Bytes()) {
		t.Fatal("expected metadata header to be added")
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	// 1682x778 source at scale 1: content 1610x745, card height 769,
	// canvas height = 92 + 16 + 769 + 18 = 895.
	if got := img.Bounds().Dy(); got != 895 {
		t.Fatalf("annotated height = %d, want 895", got)
	}

	cover := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for i := 0; i < len(cover.Pix); i += 4 {
		cover.Pix[i], cover.Pix[i+3] = 255, 255
	}
	coverPath := filepath.Join(t.TempDir(), "cover.png")
	coverFile, err := os.Create(coverPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(coverFile, cover); err != nil {
		coverFile.Close()
		t.Fatal(err)
	}
	if err := coverFile.Close(); err != nil {
		t.Fatal(err)
	}
	meta.CoverPath = coverPath
	meta.CoverVersion = "v1"
	withCover := annotateSpectrogram(buf.Bytes(), meta)
	covered, err := png.Decode(bytes.NewReader(withCover))
	if err != nil {
		t.Fatal(err)
	}
	c := covered.At(24+32, 14+32)
	r, g, b, _ := c.RGBA()
	if r>>8 < 200 || g>>8 > 50 || b>>8 > 50 {
		t.Fatalf("cover pixel = %v, want red", c)
	}
	if _, _, _, a := covered.At(0, 0).RGBA(); a != 0 {
		t.Fatalf("outer corner alpha = %d, want 0", a)
	}
	if _, _, _, a := covered.At(covered.Bounds().Dx()/2, 10).RGBA(); a != 0xffff {
		t.Fatalf("header alpha = %d, want opaque", a)
	}
}

func TestFontFamilyScorePrefersSimplifiedSans(t *testing.T) {
	sansSC := fontFamilyScore("Noto Sans CJK SC")
	monoSC := fontFamilyScore("Noto Sans Mono CJK SC")
	serifTC := fontFamilyScore("Noto Serif CJK TC")
	if sansSC <= monoSC || sansSC <= serifTC {
		t.Fatalf("scores sansSC=%d monoSC=%d serifTC=%d", sansSC, monoSC, serifTC)
	}
}

func TestAudioInfoFormatting(t *testing.T) {
	info := AudioInfo{
		Codec: "flac", BitDepth: 24, SampleRate: 96000, BitRate: 2300, Channels: 2,
		Duration: 269, Year: 2003, Genre: "流行", QualityVerdict: "genuine",
	}
	if got := formatAudioSpecs(info); got != "FLAC  ·  24 bit / 96 kHz  ·  2300 kbps  ·  双声道" {
		t.Fatalf("formatAudioSpecs = %q", got)
	}
	if got := formatAudioMeta(info); got != "时长 04:29  ·  2003  ·  流行" {
		t.Fatalf("formatAudioMeta = %q", got)
	}
	if got := qualityTagLabel("", info.QualityVerdict); got != "真无损" {
		t.Fatalf("qualityTagLabel = %q", got)
	}
	if got := formatDuration(3723); got != "1:02:03" {
		t.Fatalf("formatDuration = %q", got)
	}
}
