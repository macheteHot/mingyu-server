package online

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchMetadataCover(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 80, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	s := &Service{}
	got, err := s.FetchMetadataCover(context.Background(), "metadata", srv.URL+"/cover.png")
	if err != nil {
		t.Fatalf("FetchMetadataCover: %v", err)
	}
	if len(got) < 3 || got[0] != 0xFF || got[1] != 0xD8 || got[2] != 0xFF {
		t.Fatalf("cover was not converted to JPEG: %x", got[:min(3, len(got))])
	}
	if _, err := s.FetchMetadataCover(context.Background(), "metadata", "file:///etc/passwd"); err == nil {
		t.Fatal("non-http cover URL should fail")
	}
	if _, err := s.FetchMetadataCover(context.Background(), "metadata", ""); err == nil {
		t.Fatal("empty cover URL should fail")
	}
}
