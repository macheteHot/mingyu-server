package online

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/macheteHot/mingyu-server/internal/netproxy"
)

// Artworker returns a square album cover URL that is better than the source's
// default thumbnail. An empty URL means "no better image"; the caller keeps the
// normal thumbnail.
type Artworker interface {
	Artwork(ctx context.Context, id string) (string, error)
}

// fetchImage downloads a JPEG into dst for use as a cover.
func fetchImage(ctx context.Context, rawURL, dst string) error {
	return fetchImageWithClient(ctx, rawURL, dst, netproxy.ClientOrEnv("", 30*time.Second))
}

func fetchImageWithClient(ctx context.Context, rawURL, dst string, client *http.Client) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("cover HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		_ = os.Remove(dst)
		return err
	}
	if n < 3 {
		_ = os.Remove(dst)
		return errors.New("cover is empty")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	head := make([]byte, 3)
	if _, err := io.ReadFull(f, head); err != nil || head[0] != 0xFF || head[1] != 0xD8 || head[2] != 0xFF {
		_ = os.Remove(dst)
		return errors.New("cover is not a JPEG")
	}
	return nil
}
