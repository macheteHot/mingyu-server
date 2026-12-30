// Package plugin implements the HTTP plugin protocol defined in
// docs/plugin-protocol.md. A plugin is an external HTTP service that declares
// its capabilities in a manifest; the core talks to it with plain JSON.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/netproxy"
)

// Capability names from the v1 protocol.
const (
	CapSourceSearch    = "source.search"
	CapSourceMeta      = "source.meta"
	CapSourceResolve   = "source.resolve"
	CapSourceStream    = "source.stream"
	CapSourceLyrics    = "source.lyrics"
	CapSourceThumbnail = "source.thumbnail"
	CapLyricsSearch    = "lyrics.search"
	CapLyricsGenerate  = "lyrics.generate"
	CapMetadataSearch  = "metadata.search"
	CapArtistAvatar    = "artist.avatar"
)

type Config struct {
	ID      string `json:"id"`
	BaseURL string `json:"base_url"`
	Token   string `json:"token"`
	Enabled bool   `json:"enabled"`
}

type Manifest struct {
	APIVersion   int      `json:"api_version"`
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Prefix       string   `json:"prefix"`
	Aliases      []string `json:"aliases"`
	Capabilities []string `json:"capabilities"`
	URLPatterns  []string `json:"url_patterns,omitempty"`
	SettingsURL  string   `json:"settings_url"`
}

func (m Manifest) Has(capability string) bool {
	for _, c := range m.Capabilities {
		if c == capability {
			return true
		}
	}
	return false
}

type Track struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	Duration    int    `json:"duration"`
	CoverURL    string `json:"cover_url"`
	PageURL     string `json:"page_url"`
	Description string `json:"description"`
}

type LyricsResult struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Duration int    `json:"duration"`
	Synced   bool   `json:"synced"`
	Format   string `json:"format"`
	Content  string `json:"content"`
}

type MetadataResult struct {
	ID          string `json:"id,omitempty"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album,omitempty"`
	AlbumArtist string `json:"album_artist,omitempty"`
	Year        int    `json:"year,omitempty"`
	TrackNumber int    `json:"track_number,omitempty"`
	DiscNumber  int    `json:"disc_number,omitempty"`
	Duration    int    `json:"duration,omitempty"`
	Genre       string `json:"genre,omitempty"`
	Label       string `json:"label,omitempty"`
	ISRC        string `json:"isrc,omitempty"`
	UPC         string `json:"upc,omitempty"`
	Language    string `json:"language,omitempty"`
	PageURL     string `json:"page_url,omitempty"`
	CoverURL    string `json:"cover_url,omitempty"`
	Lyrics      string `json:"lyrics,omitempty"`
}

type Error struct {
	StatusCode int
	Code       string `json:"code"`
	Message    string `json:"message"`
	RetryAfter int    `json:"retry_after"`
}

func (e *Error) Error() string {
	code := e.Code
	if code == "" {
		code = "internal"
	}
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	return fmt.Sprintf("plugin %s: %s", code, msg)
}

func AsError(err error) (*Error, bool) {
	var pe *Error
	if errors.As(err, &pe) {
		return pe, true
	}
	return nil, false
}

type errorEnvelope struct {
	Error *Error `json:"error"`
}

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

const maxJSONBody = 8 << 20

// NewClient builds a client for one plugin config. proxy may be empty.
func NewClient(cfg Config, proxy string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		Token:   cfg.Token,
		HTTP:    netproxy.ClientOrEnv(proxy, 0),
	}
}

func (c *Client) newRequest(ctx context.Context, method, path string, query url.Values, body io.Reader) (*http.Request, error) {
	if c.BaseURL == "" {
		return nil, errors.New("plugin base_url is empty")
	}
	raw := c.BaseURL + path
	if len(query) > 0 {
		raw += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, body)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func decodeError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	pe := &Error{StatusCode: resp.StatusCode}
	var env errorEnvelope
	if len(data) > 0 && json.Unmarshal(data, &env) == nil && env.Error != nil {
		pe = env.Error
		pe.StatusCode = resp.StatusCode
	}
	if pe.Code == "" {
		pe.Code = codeForStatus(resp.StatusCode)
	}
	if ra := resp.Header.Get("Retry-After"); pe.RetryAfter <= 0 && ra != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(ra)); err == nil && n > 0 {
			pe.RetryAfter = n
		}
	}
	return pe
}

func codeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request"
	case http.StatusUnauthorized, http.StatusForbidden:
		return "auth_required"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusNotImplemented:
		return "unsupported"
	case http.StatusServiceUnavailable, http.StatusBadGateway:
		return "unavailable"
	default:
		return "internal"
	}
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, dst any) error {
	req, err := c.newRequest(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	return c.doJSON(req, dst)
}

func (c *Client) postJSON(ctx context.Context, path string, body any, dst any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodPost, path, nil, strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.doJSON(req, dst)
}

func (c *Client) doJSON(req *http.Request, dst any) error {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeError(resp)
	}
	if dst == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxJSONBody))
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBody))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decoding plugin response: %w", err)
	}
	return nil
}

func (c *Client) Manifest(ctx context.Context) (Manifest, error) {
	var m Manifest
	if err := c.getJSON(ctx, "/v1/manifest", nil, &m); err != nil {
		return Manifest{}, err
	}
	if err := ValidateManifest(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func ValidateManifest(m Manifest) error {
	if m.APIVersion != 1 {
		return fmt.Errorf("unsupported plugin api_version %d", m.APIVersion)
	}
	m.ID = strings.TrimSpace(m.ID)
	m.Prefix = strings.TrimSpace(m.Prefix)
	if m.ID == "" {
		return errors.New("plugin manifest missing id")
	}
	if m.Label == "" {
		return errors.New("plugin manifest missing label")
	}
	if m.Prefix == "" {
		return errors.New("plugin manifest missing prefix")
	}
	for _, r := range m.Prefix {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return fmt.Errorf("plugin prefix %q must be lowercase alphanumeric", m.Prefix)
		}
	}
	return nil
}

// Health checks the mandatory plugin health endpoint (GET /v1/health).
func (c *Client) Health(ctx context.Context) error {
	var out struct {
		OK bool `json:"ok"`
	}
	if err := c.getJSON(ctx, "/v1/health", nil, &out); err != nil {
		return err
	}
	if !out.OK {
		return errors.New("plugin health check returned ok=false")
	}
	return nil
}

func (c *Client) Search(ctx context.Context, q string, limit int) ([]Track, error) {
	var out struct {
		Tracks []Track `json:"tracks"`
	}
	v := url.Values{"q": {q}, "limit": {strconv.Itoa(limit)}}
	if err := c.getJSON(ctx, "/v1/source/search", v, &out); err != nil {
		return nil, err
	}
	return out.Tracks, nil
}

func (c *Client) Meta(ctx context.Context, id string) (Track, error) {
	var out Track
	if err := c.getJSON(ctx, "/v1/source/meta", url.Values{"id": {id}}, &out); err != nil {
		return Track{}, err
	}
	return out, nil
}

// ResolveURL asks a plugin to map an external page URL to its stable canonical
// locator. The locator must be accepted by meta/stream/lyrics/thumbnail.
func (c *Client) ResolveURL(ctx context.Context, rawURL string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := c.getJSON(ctx, "/v1/source/resolve", url.Values{"url": {rawURL}}, &out); err != nil {
		return "", err
	}
	id := strings.TrimSpace(out.ID)
	if id == "" {
		return "", errors.New("plugin resolve returned empty id")
	}
	return id, nil
}

// OpenStream opens the plugin's stream endpoint. rangeHeader is forwarded as
// the HTTP Range header when non-empty.
func (c *Client) OpenStream(ctx context.Context, id, rangeHeader string) (*http.Response, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/source/stream", url.Values{"id": {id}}, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Del("Accept")
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, decodeError(resp)
	}
	return resp, nil
}

func (c *Client) SourceLyrics(ctx context.Context, id, songID string) (LyricsResult, error) {
	v := url.Values{"id": {id}}
	if strings.TrimSpace(songID) != "" {
		v.Set("song_id", songID)
	}
	var out LyricsResult
	if err := c.getJSON(ctx, "/v1/source/lyrics", v, &out); err != nil {
		return LyricsResult{}, err
	}
	return out, nil
}

func (c *Client) Thumbnail(ctx context.Context, id string) (*http.Response, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/source/thumbnail", url.Values{"id": {id}}, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Del("Accept")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, decodeError(resp)
	}
	return resp, nil
}

// ArtistAvatar asks an artist.avatar plugin for an artist portrait. name is
// required; aliases are optional alternate names sent comma-separated.
func (c *Client) ArtistAvatar(ctx context.Context, name string, aliases []string) (*http.Response, error) {
	v := url.Values{"name": {name}}
	if len(aliases) > 0 {
		v.Set("aliases", strings.Join(aliases, ","))
	}
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/artist/avatar", v, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Del("Accept")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, decodeError(resp)
	}
	return resp, nil
}

func (c *Client) LyricsSearch(ctx context.Context, songID, title, artist, album string, duration, limit int) ([]LyricsResult, error) {
	var out struct {
		Results []LyricsResult `json:"results"`
	}
	v := url.Values{
		"title":  {title},
		"artist": {artist},
		"album":  {album},
	}
	if strings.TrimSpace(songID) != "" {
		v.Set("song_id", songID)
	}
	if duration > 0 {
		v.Set("duration", strconv.Itoa(duration))
	}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	if err := c.getJSON(ctx, "/v1/lyrics/search", v, &out); err != nil {
		return nil, err
	}
	return out.Results, nil
}

func (c *Client) LyricsGenerate(ctx context.Context, audioPath, title, artist, reference, songID string) (LyricsResult, error) {
	f, err := openMultipartFile(audioPath)
	if err != nil {
		return LyricsResult{}, err
	}
	defer f.Close()
	var buf strings.Builder
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("audio", "audio")
	if err != nil {
		return LyricsResult{}, err
	}
	if _, err := io.Copy(part, f); err != nil {
		return LyricsResult{}, err
	}
	for k, v := range map[string]string{"title": title, "artist": artist, "reference": reference, "song_id": songID} {
		if v != "" {
			if err := mw.WriteField(k, v); err != nil {
				return LyricsResult{}, err
			}
		}
	}
	if err := mw.Close(); err != nil {
		return LyricsResult{}, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/v1/lyrics/generate", nil, strings.NewReader(buf.String()))
	if err != nil {
		return LyricsResult{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var out LyricsResult
	if err := c.doJSON(req, &out); err != nil {
		return LyricsResult{}, err
	}
	return out, nil
}

func (c *Client) MetadataSearch(ctx context.Context, songID, title, artist, album string, duration, limit int) ([]MetadataResult, error) {
	var out struct {
		Results []MetadataResult `json:"results"`
	}
	v := url.Values{
		"title":  {title},
		"artist": {artist},
		"album":  {album},
	}
	if strings.TrimSpace(songID) != "" {
		v.Set("song_id", songID)
	}
	if duration > 0 {
		v.Set("duration", strconv.Itoa(duration))
	}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	if err := c.getJSON(ctx, "/v1/metadata/search", v, &out); err != nil {
		return nil, err
	}
	return out.Results, nil
}

// SettingsURL returns the absolute settings page URL for a plugin, or "".
func (c *Client) SettingsURL(m Manifest) string {
	if strings.TrimSpace(m.SettingsURL) == "" {
		return ""
	}
	if strings.HasPrefix(m.SettingsURL, "http://") || strings.HasPrefix(m.SettingsURL, "https://") {
		return m.SettingsURL
	}
	return c.BaseURL + "/" + strings.TrimLeft(m.SettingsURL, "/")
}

// FreshClient returns a copy with a per-request timeout.
func (c *Client) WithTimeout(d time.Duration) *Client {
	cp := *c
	hc := *c.HTTP
	hc.Timeout = d
	cp.HTTP = &hc
	return &cp
}
