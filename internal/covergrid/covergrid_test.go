package covergrid

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func solid(t *testing.T, path string, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 600, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 600; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func closeTo(got color.Color, want color.RGBA) bool {
	r, g, b, _ := got.RGBA()
	diff := func(a uint32, b uint8) bool {
		v := int32(a>>8) - int32(b)
		return v > -8 && v < 8
	}
	return diff(r, want.R) && diff(g, want.G) && diff(b, want.B)
}

func TestGridUsesFourQuadrants(t *testing.T) {
	dir := t.TempDir()
	colors := []color.RGBA{
		{220, 30, 40, 255}, {30, 200, 60, 255}, {40, 60, 220, 255}, {230, 220, 40, 255},
	}
	srcs := make([]string, 4)
	for i, c := range colors {
		srcs[i] = filepath.Join(dir, string(rune('a'+i))+".jpg")
		solid(t, srcs[i], c)
	}
	dst := filepath.Join(dir, "grid.jpg")
	if !Ensure(context.Background(), dst, srcs) {
		t.Fatal("Ensure failed")
	}
	img := load(t, dst)
	b := img.Bounds()
	check := func(x, y int, want color.RGBA) {
		if !closeTo(img.At(x, y), want) {
			r, g, bl, _ := img.At(x, y).RGBA()
			t.Fatalf("pixel (%d,%d) = %d,%d,%d; want %v", x, y, r>>8, g>>8, bl>>8, want)
		}
	}
	check(b.Dx()/4, b.Dy()/4, colors[0])
	check(b.Dx()*3/4, b.Dy()/4, colors[1])
	check(b.Dx()/4, b.Dy()*3/4, colors[2])
	check(b.Dx()*3/4, b.Dy()*3/4, colors[3])

	// A repeated source fills the remaining quadrants.
	dst2 := filepath.Join(dir, "two.jpg")
	if !Ensure(context.Background(), dst2, srcs[:2]) {
		t.Fatal("Ensure with two sources failed")
	}
	two := load(t, dst2)
	if !closeTo(two.At(450, 450), colors[1]) {
		t.Fatal("the repeated cover did not fill the last quadrant")
	}
}

func TestEnsureReusesUnchangedGrid(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.jpg")
	solid(t, src, color.RGBA{10, 20, 30, 255})
	dst := filepath.Join(dir, "grid.jpg")
	if !Ensure(context.Background(), dst, []string{src}) {
		t.Fatal("first Ensure failed")
	}
	before, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !Ensure(context.Background(), dst, []string{src}) {
		t.Fatal("second Ensure failed")
	}
	after, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("an unchanged grid was rebuilt")
	}
}
