package libraryfs

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestCoverJPEG(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 128, 128))); err != nil {
		t.Fatal(err)
	}
	if _, err := CoverJPEG(b.Bytes(), 64); err == nil {
		t.Fatal("oversized image accepted")
	}
	data, err := CoverJPEG(b.Bytes(), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, err = CoverJPEG(data[:len(data)/2], 1024); err == nil {
		t.Fatal("truncated JPEG accepted")
	}
}
