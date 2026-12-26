package online

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Share resolution errors. The API layer maps these to HTTP errors and Chinese
// user-facing messages.
var (
	ErrShareMissingURL  = errors.New("no link found")
	ErrShareBlocked     = errors.New("link is not allowed")
	ErrShareUnsupported = errors.New("link cannot be resolved")
	ErrShareTimeout     = errors.New("share resolution timed out")
)

const (
	shareDefaultLimit = 50
	shareMaxLimit     = 100
	shareCacheTTL     = 10 * time.Minute
	maxShareEntries   = 256
	maxShareRedirects = 8
)

// ShareRequest is the parsed resolveShare input.
type ShareRequest struct {
	URL   string
	Text  string
	Limit int
}

// ShareResult is the provider-independent resolveShare payload. Songs use the
// same Track shape as search results and are mapped to standard Song rows by
// the API layer.
type ShareResult struct {
	Kind     string
	Source   string
	Title    string
	Subtitle string
	CoverArt string
	URL      string
	Message  string
	Songs    []Track
}

type shareCacheEntry struct {
	at     time.Time
	result ShareResult
}

// Seams for tests; production always follows redirects with SSRF validation
// and probes direct-audio content types over the network.
var (
	shareFollow     = followShareRedirects
	shareAudioProbe = probeShareAudio
)

var shareAudioExtensions = map[string]bool{
	".mp3": true, ".m4a": true, ".flac": true, ".aac": true,
	".ogg": true, ".opus": true, ".wav": true, ".wma": true,
}

// ResolveShare extracts a link from url/text, follows redirects and resolves it
// through the configured plugin sources or a direct audio link.
func (s *Service) ResolveShare(ctx context.Context, req ShareRequest) (ShareResult, error) {
	raw := strings.TrimSpace(req.URL)
	if raw == "" {
		raw = strings.TrimSpace(req.Text)
	}
	if raw == "" {
		return ShareResult{}, ErrShareMissingURL
	}
	link, ok := extractURL(raw)
	if !ok {
		return ShareResult{}, ErrShareMissingURL
	}
	if err := validateShareURL(ctx, link, false); err != nil {
		if errors.Is(err, ErrShareBlocked) {
			return ShareResult{}, err
		}
		return ShareResult{}, ErrShareBlocked
	}
	limit := req.Limit
	if limit <= 0 {
		limit = shareDefaultLimit
	}
	if limit > shareMaxLimit {
		limit = shareMaxLimit
	}
	key := link + "|" + strconv.Itoa(limit)
	if cached, ok := s.shareCacheGet(key); ok {
		s.startShareDownloads(ctx, cached.Songs)
		return cached, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := s.resolveShareLink(ctx, link, limit)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return ShareResult{}, ErrShareTimeout
		}
		return ShareResult{}, err
	}
	s.shareCachePut(key, result)
	// Sharing a link should persist its songs immediately, without waiting for
	// the client to start playback. This reuses the same auto-download pipeline
	// as streaming a virtual id; EnsureDownload handles disk floors and limits.
	s.startShareDownloads(ctx, result.Songs)
	return result, nil
}

// startShareDownloads queues the same background download + index pipeline a
// stream request uses. It is best-effort and never blocks resolution.
func (s *Service) startShareDownloads(ctx context.Context, songs []Track) {
	if s == nil || !s.cfg.AutoDownload {
		return
	}
	for _, t := range songs {
		if t.Source == "local" || t.Prefix == "" || t.ID == "" || t.Prefix == HintPrefix {
			continue
		}
		src := s.sourceByPrefix(t.Prefix)
		if src == nil {
			continue
		}
		if s.store != nil {
			if lt, err := s.store.TrackByOrigin(ctx, src.Def().Name, t.ID); err == nil && lt.FilePath != "" {
				continue
			}
		}
		s.EnsureDownload(t.Prefix, t.ID)
	}
}

func (s *Service) resolveShareLink(ctx context.Context, link string, limit int) (ShareResult, error) {
	final := link
	if !shareParsable(s, link) && shareAudioSuffix(link) == "" && shareNeedsRedirect(link) {
		followed, err := shareFollow(ctx, link, false)
		if err != nil {
			if errors.Is(err, ErrShareBlocked) {
				return ShareResult{}, ErrShareBlocked
			}
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				return ShareResult{}, ErrShareTimeout
			}
			// A redirect lookup failure should not discard a URL the generic
			// source may still be able to handle.
			followed = link
		}
		if followed != "" {
			final = followed
		}
	}
	if err := validateShareURL(ctx, final, false); err != nil {
		if errors.Is(err, ErrShareBlocked) {
			return ShareResult{}, ErrShareBlocked
		}
		return ShareResult{}, ErrShareBlocked
	}

	if prefix, id, ok := s.ParseRef(final); ok && prefix != HintPrefix {
		return s.resolveShareRef(ctx, prefix, id, final, limit)
	}
	if suffix := shareAudioSuffix(final); suffix != "" {
		return shareAudioResult(final, suffix), nil
	}
	if prefix, ok := s.matchURLSource(ctx, final); ok {
		return s.resolveShareRef(ctx, prefix, final, final, limit)
	}

	prefix, linkSource := s.linkOnlySource()
	if linkSource == nil {
		if ok := shareAudioProbe(ctx, final); ok {
			return shareAudioResult(final, ".mp3"), nil
		}
		return ShareResult{}, ErrShareUnsupported
	}
	track, err := linkSource.Meta(ctx, final)
	if err == nil {
		if track.Prefix == "" {
			track.Prefix = prefix
		}
		if track.ID == "" {
			track.ID = final
		}
		if track.Source == "" {
			track.Source = linkSource.Def().Name
		}
		return shareSingleResult("track", linkSource.Def().Name, final, track, limit), nil
	}
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return ShareResult{}, ErrShareTimeout
	}
	if ok := shareAudioProbe(ctx, final); ok {
		return shareAudioResult(final, ".mp3"), nil
	}
	return ShareResult{}, ErrShareUnsupported
}

func (s *Service) resolveShareRef(ctx context.Context, prefix, id, link string, limit int) (ShareResult, error) {
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return ShareResult{}, ErrShareUnsupported
	}
	track, err := s.Meta(ctx, prefix, id)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return ShareResult{}, ErrShareTimeout
		}
		return ShareResult{}, ErrShareUnsupported
	}
	if track.Source == "" {
		track.Source = src.Def().Name
	}
	if track.Prefix == "" {
		track.Prefix = prefix
	}
	if track.ID == "" {
		track.ID = id
	}
	return shareSingleResult("track", src.Def().Name, link, track, limit), nil
}

func shareSingleResult(kind, source, link string, track Track, limit int) ShareResult {
	tracks := []Track{track}
	message := ""
	if limit > 0 && len(tracks) > limit {
		tracks = tracks[:limit]
		message = fmt.Sprintf("结果较多，仅返回前 %d 首", limit)
	}
	title := track.Title
	if title == "" {
		title = track.Uploader
	}
	return ShareResult{
		Kind:     kind,
		Source:   source,
		Title:    title,
		Subtitle: track.Uploader,
		URL:      link,
		Message:  message,
		Songs:    tracks,
	}
}

func shareAudioResult(link, _ string) ShareResult {
	u, err := url.Parse(link)
	title := ""
	if err == nil {
		base := path.Base(u.Path)
		if base != "/" && base != "." && base != "" {
			if unescaped, uerr := url.PathUnescape(base); uerr == nil {
				base = unescaped
			}
			title = strings.TrimSuffix(base, path.Ext(base))
		}
	}
	if title == "" {
		title = "直链音频"
	}
	track := Track{
		Source:   "web",
		Prefix:   "url",
		ID:       link,
		Title:    title,
		Duration: 0,
	}
	return ShareResult{
		Kind:   "audio",
		Source: "web",
		Title:  title,
		URL:    link,
		Songs:  []Track{track},
	}
}

func shareAudioSuffix(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if shareAudioExtensions[ext] {
		return ext
	}
	return ""
}

func shareParsable(s *Service, raw string) bool {
	_, _, ok := s.ParseRef(raw)
	return ok
}

func shareNeedsRedirect(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != ""
}

// linkOnlySource finds a plugin source without text search (usually the
// generic pasted-URL plugin) for share-link fallback.
func (s *Service) linkOnlySource() (string, *Chain) {
	for _, chain := range s.sources {
		if def := chain.Def(); def.LinkOnly {
			return def.Prefix, chain
		}
	}
	return "", nil
}

// validateShareURL rejects non-http(s) URLs, credentials and hosts that are or
// resolve to non-public addresses.
func validateShareURL(ctx context.Context, raw string, allowPrivate bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: invalid url", ErrShareBlocked)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: invalid scheme", ErrShareBlocked)
	}
	if allowPrivate {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return fmt.Errorf("%w: local host", ErrShareBlocked)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !isPublicShareIP(addr) {
			return fmt.Errorf("%w: non-public ip", ErrShareBlocked)
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("%w: cannot resolve host", ErrShareBlocked)
	}
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip.IP)
		if !ok || !isPublicShareIP(addr) {
			return fmt.Errorf("%w: non-public ip", ErrShareBlocked)
		}
	}
	return nil
}

func isPublicShareIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsInterfaceLocalMulticast() {
		return false
	}
	if addr.Is4() {
		b := addr.As4()
		// Reject special-purpose/documentation/CGNAT ranges.
		switch {
		case b[0] == 0:
			return false
		case b[0] == 100 && b[1] >= 64 && b[1] <= 127:
			return false
		case b[0] == 192 && b[1] == 0 && (b[2] == 0 || b[2] == 2):
			return false
		case b[0] == 198 && (b[1] == 18 || b[1] == 19):
			return false
		case b[0] == 198 && b[1] == 51 && b[2] == 100:
			return false
		case b[0] == 203 && b[1] == 0 && b[2] == 113:
			return false
		case b[0] >= 224:
			return false
		}
	}
	return true
}

func newShareHTTPClient(ctx context.Context, allowPrivate bool) *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxShareRedirects {
				return errors.New("too many redirects")
			}
			return validateShareURL(ctx, req.URL.String(), allowPrivate)
		},
	}
}

// followShareRedirects follows 301/302/307/308 chains with per-hop URL
// validation. HEAD is tried first; sites that reject it are retried with a
// one-byte GET.
func followShareRedirects(ctx context.Context, raw string, allowPrivate bool) (string, error) {
	if err := validateShareURL(ctx, raw, allowPrivate); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client := newShareHTTPClient(ctx, allowPrivate)
	var lastErr error
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		req, err := http.NewRequestWithContext(ctx, method, raw, nil)
		if err != nil {
			return "", fmt.Errorf("%w: invalid url", ErrShareBlocked)
		}
		req.Header.Set("User-Agent", userAgent)
		if method == http.MethodGet {
			req.Header.Set("Range", "bytes=0-0")
		}
		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, ErrShareBlocked) {
				return "", err
			}
			lastErr = err
			continue
		}
		final := resp.Request.URL.String()
		status := resp.StatusCode
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		if err == nil && (method == http.MethodGet || !headRejectedStatus(status)) {
			return final, nil
		}
	}
	if lastErr != nil {
		return raw, nil
	}
	return raw, nil
}

func headRejectedStatus(status int) bool {
	return status == http.StatusMethodNotAllowed ||
		status == http.StatusNotImplemented ||
		status == http.StatusForbidden
}

// probeShareAudio issues a one-byte request to detect a direct audio response
// when the URL path has no audio extension.
func probeShareAudio(ctx context.Context, raw string) bool {
	if err := validateShareURL(ctx, raw, false); err != nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client := newShareHTTPClient(probeCtx, false)
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, raw, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	return strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "application/ogg")
}

func (s *Service) shareCacheGet(key string) (ShareResult, bool) {
	s.shareMu.Lock()
	defer s.shareMu.Unlock()
	e, ok := s.shareCache[key]
	if !ok || time.Since(e.at) >= shareCacheTTL {
		return ShareResult{}, false
	}
	result := e.result
	result.Songs = append([]Track(nil), e.result.Songs...)
	return result, true
}

func (s *Service) shareCachePut(key string, result ShareResult) {
	s.shareMu.Lock()
	defer s.shareMu.Unlock()
	now := time.Now()
	if len(s.shareCache) >= maxShareEntries {
		var oldestKey string
		var oldestAt time.Time
		for k, e := range s.shareCache {
			if now.Sub(e.at) >= shareCacheTTL {
				delete(s.shareCache, k)
				continue
			}
			if oldestAt.IsZero() || e.at.Before(oldestAt) {
				oldestKey, oldestAt = k, e.at
			}
		}
		if _, exists := s.shareCache[key]; !exists && len(s.shareCache) >= maxShareEntries {
			delete(s.shareCache, oldestKey)
		}
	}
	copyResult := result
	copyResult.Songs = append([]Track(nil), result.Songs...)
	s.shareCache[key] = shareCacheEntry{at: now, result: copyResult}
}
