package libraryfs

import (
	"bytes"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
)

// CoverJPEG checks the actual image bytes: upstreams sometimes return a PNG
// under a .jpg URL and Content-Type. Avoid recompressing genuine JPEGs.
func CoverJPEG(data []byte, maxSide int) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if min(cfg.Width, cfg.Height) < 64 || max(cfg.Width, cfg.Height) > maxSide {
		return nil, os.ErrInvalid
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if format == "jpeg" {
		return data, nil
	}
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
	return buf.Bytes(), err
}

// SaveCover replaces a cached image atomically after the caller validates it.
func SaveCover(dir, id string, data []byte) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".cover-*.jpg")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), CoverPath(dir, id))
}
