// Package covergrid renders a playlist cover from the album art of its first
// entries: a 2x2 grid, or the covers of fewer entries repeated to fill it.
package covergrid

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // album covers may be PNG even when the cache names them .jpg
	"os"
	"sync"
)

const side = 600 // output size; each cell is half of that

var mu sync.Mutex

// Ensure writes a 2x2 grid of the given cover files to dst and reports whether
// it did. It reuses dst when the sources have not changed (path, size or
// mtime), so a playlist page can call it on every request.
func Ensure(ctx context.Context, dst string, sources []string) bool {
	if len(sources) == 0 {
		return false
	}
	key := keyFor(sources)
	mu.Lock()
	defer mu.Unlock()
	if current, err := os.ReadFile(dst + ".key"); err == nil && string(current) == key {
		if _, err := os.Stat(dst); err == nil {
			return true
		}
	}
	img, ok := render(ctx, sources)
	if !ok {
		return false
	}
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return false
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 85}); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return false
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return false
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return false
	}
	_ = os.WriteFile(dst+".key", []byte(key), 0o644)
	return true
}

// keyFor fingerprints the sources so a changed album cover rebuilds the grid.
func keyFor(sources []string) string {
	h := sha256.New()
	for _, src := range sources {
		st, err := os.Stat(src)
		if err != nil {
			fmt.Fprintf(h, "%s|err;", src)
			continue
		}
		fmt.Fprintf(h, "%s|%d|%d;", src, st.Size(), st.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))
}

func render(ctx context.Context, sources []string) (image.Image, bool) {
	cells := make([]image.Image, 0, 4)
	for _, src := range sources {
		if len(cells) == 4 || ctx.Err() != nil {
			break
		}
		f, err := os.Open(src)
		if err != nil {
			continue
		}
		img, _, err := image.Decode(f)
		_ = f.Close()
		if err != nil {
			continue
		}
		cells = append(cells, img)
	}
	if len(cells) == 0 {
		return nil, false
	}
	for len(cells) < 4 {
		cells = append(cells, cells[len(cells)-1])
	}

	canvas := image.NewRGBA(image.Rect(0, 0, side, side))
	for i, img := range cells {
		x, y := (i%2)*side/2, (i/2)*side/2
		scaleInto(canvas, image.Rect(x, y, x+side/2, y+side/2), img)
	}
	return canvas, true
}

// scaleInto box-filters src into dst. Album art is usually 600x600 or larger,
// so averaging is both fast and free of the aliasing nearest-neighbour shows.
func scaleInto(dst *image.RGBA, box image.Rectangle, src image.Image) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	for y := 0; y < box.Dy(); y++ {
		y0 := b.Min.Y + y*sh/box.Dy()
		y1 := b.Min.Y + (y+1)*sh/box.Dy()
		if y1 <= y0 {
			y1 = y0 + 1
		}
		if y1 > b.Max.Y {
			y1 = b.Max.Y
		}
		for x := 0; x < box.Dx(); x++ {
			x0 := b.Min.X + x*sw/box.Dx()
			x1 := b.Min.X + (x+1)*sw/box.Dx()
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if x1 > b.Max.X {
				x1 = b.Max.X
			}
			var r, g, bl, a uint64
			n := uint64((x1 - x0) * (y1 - y0))
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					r += uint64(cr)
					g += uint64(cg)
					bl += uint64(cb)
					a += uint64(ca)
				}
			}
			dst.SetRGBA(box.Min.X+x, box.Min.Y+y, color.RGBA{
				R: uint8(r / n >> 8),
				G: uint8(g / n >> 8),
				B: uint8(bl / n >> 8),
				A: uint8(a / n >> 8),
			})
		}
	}
}
