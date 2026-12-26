package apiv1

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultUpdateFeedURL is the GitHub Releases Atom feed for this project.
	DefaultUpdateFeedURL = "https://github.com/macheteHot/mingyu-server/releases.atom"

	updateCheckTimeout = 4 * time.Second
	updateCacheTTL     = 30 * time.Minute
	updateFailureTTL   = 5 * time.Minute
	maxReleaseNotesLen = 8192
)

// UpdateInfo describes the newest GitHub release compared with this server.
type UpdateInfo struct {
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	ReleaseNotes    string `json:"releaseNotes,omitempty"`
	PublishedAt     string `json:"publishedAt,omitempty"`
}

type updateChecker struct {
	mu        sync.Mutex
	feedURL   string
	client    *http.Client
	cache     *UpdateInfo
	checkedAt time.Time
	lastErr   error
}

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title   string   `xml:"title"`
	Updated string   `xml:"updated"`
	Link    atomLink `xml:"link"`
	Content atomText `xml:"content"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
}

type atomText struct {
	Value string `xml:",chardata"`
}

func newUpdateChecker(feedURL string) updateChecker {
	return updateChecker{
		feedURL: feedURL,
		client:  &http.Client{Timeout: updateCheckTimeout},
	}
}

// serverUpdate returns cached GitHub Releases metadata, refreshing it when the
// cache is stale. Network errors are cached briefly and return nil so server
// info stays available offline.
func (s *Server) serverUpdate(ctx context.Context) *UpdateInfo {
	c := &s.update
	c.mu.Lock()
	if c.feedURL == "" {
		c.mu.Unlock()
		return nil
	}
	now := time.Now()
	if c.cache != nil && now.Sub(c.checkedAt) < updateCacheTTL {
		info := *c.cache
		c.mu.Unlock()
		return &info
	}
	if c.cache == nil && !c.checkedAt.IsZero() && now.Sub(c.checkedAt) < updateFailureTTL {
		c.mu.Unlock()
		return nil
	}
	feedURL := c.feedURL
	client := c.client
	c.mu.Unlock()

	if client == nil {
		client = &http.Client{Timeout: updateCheckTimeout}
	}
	info, err := fetchLatestRelease(ctx, client, feedURL)
	c.mu.Lock()
	c.checkedAt = time.Now()
	if err != nil {
		c.cache = nil
		c.lastErr = err
		c.mu.Unlock()
		if s.log != nil {
			s.log.Warn("check server update from GitHub Releases", "err", err)
		}
		return nil
	}
	info.UpdateAvailable = isNewerVersion(info.LatestVersion, ServerVersion)
	c.cache = info
	c.lastErr = nil
	c.mu.Unlock()
	out := *info
	return &out
}

func fetchLatestRelease(ctx context.Context, client *http.Client, feedURL string) (*UpdateInfo, error) {
	reqCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/atom+xml, application/xml")
	req.Header.Set("User-Agent", "mingyu-server/"+ServerVersion)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &updateHTTPError{status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, err
	}
	if len(feed.Entries) == 0 {
		return &UpdateInfo{}, nil
	}
	entry := feed.Entries[0]
	info := &UpdateInfo{
		LatestVersion: strings.TrimSpace(entry.Title),
		ReleaseURL:    strings.TrimSpace(entry.Link.Href),
		PublishedAt:   strings.TrimSpace(entry.Updated),
		ReleaseNotes:  truncateUTF8(strings.TrimSpace(entry.Content.Value), maxReleaseNotesLen),
	}
	return info, nil
}

type updateHTTPError struct {
	status int
}

func (e *updateHTTPError) Error() string {
	return "GitHub Releases feed returned HTTP " + strconv.Itoa(e.status)
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && s[len(s)-1]&0xc0 == 0x80 {
		s = s[:len(s)-1]
	}
	return s
}

// isNewerVersion reports whether latest is a higher numeric version than
// current. Leading "v"/"V" and prerelease/metadata suffixes are ignored.
func isNewerVersion(latest, current string) bool {
	la, okA := parseVersion(latest)
	ca, okB := parseVersion(current)
	if !okA || !okB {
		return false
	}
	n := len(la)
	if len(ca) > n {
		n = len(ca)
	}
	for i := 0; i < n; i++ {
		var a, b int
		if i < len(la) {
			a = la[i]
		}
		if i < len(ca) {
			b = ca[i]
		}
		if a != b {
			return a > b
		}
	}
	return false
}

func parseVersion(v string) ([]int, bool) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	if v == "" {
		return nil, false
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}
