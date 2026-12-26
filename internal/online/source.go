package online

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

// Source identifies a source backend and how its ids and page URLs look. The actual
// work is split into the capability interfaces below, so one source can be
// backed by several backends chained in priority order.
type Source interface {
	Def() sourcecfg.Definition
	// Validate reports whether id belongs to this source.
	Validate(id string) bool
	// ParseURL extracts a source id from a page URL.
	ParseURL(s string) (string, bool)
	// PageURL builds the canonical page URL for an id.
	PageURL(id string) string
}

// Searcher returns search results without downloading anything.
type Searcher interface {
	Search(ctx context.Context, query string, limit int) ([]Track, error)
}

// SongSearcher can narrow a recommendation lookup to catalogue recordings.
type SongSearcher interface {
	SearchSongs(ctx context.Context, query string, limit int) ([]Track, error)
}

// Lookup returns metadata for one id.
type Lookup interface {
	Meta(ctx context.Context, id string) (Track, error)
}

// Resolver returns a directly playable media URL.
type Resolver interface {
	Resolve(ctx context.Context, id string) (string, error)
}

// ResolveResult is a resolved media URL plus optional per-track request
// headers and expiry. HTTP plugins can return both.
// the URL.
type ResolveResult struct {
	URL       string
	Headers   map[string]string
	ExpiresAt time.Time
}

// ResolveInfoer is implemented by backends that return headers or expiry along
// with the media URL.
type ResolveInfoer interface {
	ResolveInfo(ctx context.Context, id string) (ResolveResult, error)
}

// Streamer writes audio bytes through its own downloader. It is the fallback
// when a resolved URL is rejected by the upstream CDN.
type Streamer interface {
	Pipe(ctx context.Context, w io.Writer, id string) error
}

// Downloader writes the track into dir. The directory is owned by the caller
// and may be reset before each backend attempt.
type Downloader interface {
	Download(ctx context.Context, id, dir string) error
}

// Thumbnailer writes a cover next to destBase (which has no extension).
type Thumbnailer interface {
	FetchThumbnail(ctx context.Context, id, destBase string) error
}

// Headerer adds source-specific headers to proxied media requests.
type Headerer interface {
	RequestHeaders() map[string]string
}

// StoredNotifier is implemented by backends that want to be told after a track
// has been downloaded and indexed into the library.
type StoredNotifier interface {
	NotifyStored(ctx context.Context, id string) error
}

// LyricProvider returns lyrics that the source itself ships with a track. A
// A source backend without this capability simply does not implement
// this interface; a source without it is skipped, not treated as an error.
type LyricProvider interface {
	Lyrics(ctx context.Context, id string) (string, error)
}

// Chain routes each capability to the first backend that supports it and
// succeeds. Backends are tried in order, which makes fallbacks explicit.
type Chain struct {
	identity      Source
	backends      []Source
	onSearchError func(error)
}

func newChain(identity Source, backends ...Source) *Chain {
	nonNil := make([]Source, 0, len(backends))
	for _, b := range backends {
		if b != nil {
			nonNil = append(nonNil, b)
		}
	}
	return &Chain{identity: identity, backends: nonNil}
}

func (c *Chain) Def() sourcecfg.Definition        { return c.identity.Def() }
func (c *Chain) Validate(id string) bool          { return c.identity.Validate(id) }
func (c *Chain) ParseURL(s string) (string, bool) { return c.identity.ParseURL(s) }
func (c *Chain) PageURL(id string) string         { return c.identity.PageURL(id) }

func (c *Chain) NotifyStored(ctx context.Context, id string) error {
	var errs []error
	for _, b := range c.backends {
		n, ok := b.(StoredNotifier)
		if !ok {
			continue
		}
		if err := n.NotifyStored(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
			continue
		}
		return nil
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (c *Chain) Search(ctx context.Context, query string, limit int) ([]Track, error) {
	return c.search(ctx, query, limit, false)
}

func (c *Chain) search(ctx context.Context, query string, limit int, songsOnly bool) ([]Track, error) {
	var errs []error
	for _, b := range c.backends {
		s, ok := b.(Searcher)
		if !ok {
			continue
		}
		search := s.Search
		if songs, ok := b.(SongSearcher); ok && songsOnly {
			search = songs.SearchSongs
		}
		tracks, err := search(ctx, query, limit)
		if err == nil {
			if len(tracks) == 0 && len(errs) > 0 {
				continue
			}
			return tracks, nil
		}
		if c.onSearchError != nil {
			c.onSearchError(err)
		}
		errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
	}
	return nil, c.capabilityError("search", errs)
}

func (c *Chain) Meta(ctx context.Context, id string) (Track, error) {
	var errs []error
	for _, b := range c.backends {
		l, ok := b.(Lookup)
		if !ok {
			continue
		}
		track, err := l.Meta(ctx, id)
		if err == nil {
			return track, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
	}
	return Track{}, c.capabilityError("metadata lookup", errs)
}

func (c *Chain) Resolve(ctx context.Context, id string) (string, error) {
	res, err := c.ResolveInfo(ctx, id)
	return res.URL, err
}

func (c *Chain) ResolveInfo(ctx context.Context, id string) (ResolveResult, error) {
	var errs []error
	for _, b := range c.backends {
		if r, ok := b.(ResolveInfoer); ok {
			res, err := r.ResolveInfo(ctx, id)
			if err == nil {
				return res, nil
			}
			errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
			continue
		}
		r, ok := b.(Resolver)
		if !ok {
			continue
		}
		u, err := r.Resolve(ctx, id)
		if err == nil {
			return ResolveResult{URL: u}, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
	}
	return ResolveResult{}, c.capabilityError("resolve", errs)
}

func (c *Chain) Pipe(ctx context.Context, w io.Writer, id string) error {
	for _, b := range c.backends {
		s, ok := b.(Streamer)
		if ok {
			return s.Pipe(ctx, w, id)
		}
	}
	return c.capabilityError("stream", nil)
}

func (c *Chain) Download(ctx context.Context, id, dir string) error {
	var errs []error
	for _, b := range c.backends {
		d, ok := b.(Downloader)
		if !ok {
			continue
		}
		// A previous backend may have left a partial file behind.
		if err := resetDir(dir); err != nil {
			return err
		}
		if err := d.Download(ctx, id, dir); err == nil {
			return nil
		} else {
			errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
		}
	}
	return c.capabilityError("download", errs)
}

func (c *Chain) Artwork(ctx context.Context, id string) (string, error) {
	for _, b := range c.backends {
		if a, ok := b.(Artworker); ok {
			if u, err := a.Artwork(ctx, id); err == nil && u != "" {
				return u, nil
			}
		}
	}
	return "", nil
}

func (c *Chain) FetchThumbnail(ctx context.Context, id, destBase string) error {
	var errs []error
	for _, b := range c.backends {
		t, ok := b.(Thumbnailer)
		if !ok {
			continue
		}
		if err := t.FetchThumbnail(ctx, id, destBase); err == nil {
			return nil
		} else {
			errs = append(errs, fmt.Errorf("%s: %w", b.Def().Name, err))
		}
	}
	return c.capabilityError("cover fetch", errs)
}

func (c *Chain) RequestHeaders() map[string]string {
	out := map[string]string{}
	for _, b := range c.backends {
		h, ok := b.(Headerer)
		if !ok {
			continue
		}
		for k, v := range h.RequestHeaders() {
			out[k] = v
		}
	}
	return out
}

func (c *Chain) capabilityError(op string, errs []error) error {
	if len(errs) == 0 {
		return fmt.Errorf("%s does not support %s", c.Def().Name, op)
	}
	return fmt.Errorf("%s %s failed: %w", c.Def().Name, op, errors.Join(errs...))
}

func resetDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o755)
}

// hostMatches reports whether host is one of the domains or a subdomain.
func hostMatches(host string, domains ...string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}
