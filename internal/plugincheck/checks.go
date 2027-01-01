package plugincheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/plugin"
)

func (c *checker) checkCapabilities(ctx context.Context) {
	if c.manifest.Has(plugin.CapSourceSearch) {
		c.checkSourceSearch(ctx)
	}
	if c.manifest.Has(plugin.CapSourceResolve) {
		c.checkSourceResolve(ctx)
	}
	if c.manifest.Has(plugin.CapSourceMeta) {
		c.checkSourceMeta(ctx)
	}
	if c.manifest.Has(plugin.CapSourceStream) {
		c.checkSourceStream(ctx)
	}
	if c.manifest.Has(plugin.CapSourceThumbnail) {
		c.checkSourceThumbnail(ctx)
	}
	if c.manifest.Has(plugin.CapSourceLyrics) {
		c.checkSourceLyrics(ctx)
	}
	if c.manifest.Has(plugin.CapLyricsSearch) {
		c.checkLyricsSearch(ctx)
	}
	if c.manifest.Has(plugin.CapMetadataSearch) {
		c.checkMetadataSearch(ctx)
	}
	if c.manifest.Has(plugin.CapLyricsGenerate) {
		c.checkLyricsGenerate(ctx)
	}
	if c.manifest.Has(plugin.CapArtistAvatar) {
		c.checkArtistAvatar(ctx)
	}
}

func decodeObjectField(body []byte, field string, dst any) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return fmt.Errorf("响应不是合法 JSON 对象：%w", err)
	}
	raw, ok := obj[field]
	if !ok {
		return fmt.Errorf("响应缺少 %q 字段", field)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("响应字段 %q 格式错误：%w", field, err)
	}
	return nil
}

func validateTrack(t plugin.Track) []string {
	var issues []string
	if strings.TrimSpace(t.ID) == "" {
		issues = append(issues, "缺少 id")
	}
	if strings.TrimSpace(t.Title) == "" {
		issues = append(issues, "缺少 title")
	}
	return issues
}

func (c *checker) sampleTrackID() (string, string) {
	if id := strings.TrimSpace(c.opts.TrackID); id != "" {
		return id, "--track-id"
	}
	if id := strings.TrimSpace(c.resolvedID); id != "" {
		return id, "source.resolve"
	}
	if c.hasMeta && strings.TrimSpace(c.metaTrack.ID) != "" {
		return strings.TrimSpace(c.metaTrack.ID), "source.meta"
	}
	if c.hasSample && strings.TrimSpace(c.sampleTrack.ID) != "" {
		return strings.TrimSpace(c.sampleTrack.ID), "source.search"
	}
	return "", ""
}

func (c *checker) sampleQuery() (title, artist, album string, duration int) {
	title = strings.TrimSpace(c.opts.Title)
	artist = strings.TrimSpace(c.opts.Artist)
	album = strings.TrimSpace(c.opts.Album)
	duration = c.opts.Duration
	pick := func(t plugin.Track) {
		if title == "" {
			title = strings.TrimSpace(t.Title)
		}
		if artist == "" {
			artist = strings.TrimSpace(t.Artist)
		}
		if album == "" {
			album = strings.TrimSpace(t.Album)
		}
		if duration <= 0 {
			duration = t.Duration
		}
	}
	if c.hasSample {
		pick(c.sampleTrack)
	}
	if c.hasMeta {
		pick(c.metaTrack)
	}
	if title == "" {
		title = "test"
	}
	if artist == "" {
		artist = "test"
	}
	return title, artist, album, duration
}

func (c *checker) checkSourceSearch(ctx context.Context) {
	q := url.Values{"q": {c.opts.Query}, "limit": {strconv.Itoa(c.opts.Limit)}}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/source/search", q, nil, "", nil, c.capabilityTimeout(plugin.CapSourceSearch), false)
	if err != nil {
		c.fail("source.search", "请求失败："+err.Error(), "")
		return
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("source.search", res, "")
		return
	}
	var tracks []plugin.Track
	if err := decodeObjectField(res.Body, "tracks", &tracks); err != nil {
		c.fail("source.search", err.Error(), truncate(string(res.Body), 500))
		return
	}
	if len(tracks) == 0 {
		c.warn("source.search", "请求成功但返回 0 条结果（可用 --query 指定查询词）", "")
		return
	}
	var issues []string
	noDuration := 0
	for i, t := range tracks {
		if p := validateTrack(t); len(p) > 0 {
			issues = append(issues, fmt.Sprintf("tracks[%d]: %s", i, strings.Join(p, "、")))
		}
		if t.Duration <= 0 {
			noDuration++
		}
		if !c.hasSample && strings.TrimSpace(t.ID) != "" && strings.TrimSpace(t.Title) != "" {
			c.sampleTrack = t
			c.hasSample = true
		}
	}
	if len(issues) > 0 {
		c.fail("source.search", fmt.Sprintf("返回 %d 条，其中存在字段错误", len(tracks)), strings.Join(issues, "\n"))
		return
	}
	if noDuration > 0 {
		c.warn("source.search", fmt.Sprintf("返回 %d 条，其中 %d 条 duration<=0（核心会过滤）", len(tracks), noDuration), "")
		return
	}
	c.pass("source.search", fmt.Sprintf("返回 %d 条有效曲目（q=%s）", len(tracks), c.opts.Query), "")
}

func (c *checker) checkSourceResolve(ctx context.Context) {
	if strings.TrimSpace(c.opts.Link) == "" {
		c.skip("source.resolve", "未提供 --link，跳过解析测试")
		return
	}
	q := url.Values{"url": {c.opts.Link}}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/source/resolve", q, nil, "", nil, c.capabilityTimeout(plugin.CapSourceResolve), false)
	if err != nil {
		c.fail("source.resolve", "请求失败："+err.Error(), "")
		return
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("source.resolve", res, "")
		return
	}
	var id string
	if err := decodeObjectField(res.Body, "id", &id); err != nil {
		c.fail("source.resolve", err.Error(), truncate(string(res.Body), 500))
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		c.fail("source.resolve", "返回的 id 为空", "")
		return
	}
	c.resolvedID = id
	c.pass("source.resolve", fmt.Sprintf("url -> %s", id), "")
}

func (c *checker) checkSourceMeta(ctx context.Context) {
	id := strings.TrimSpace(c.opts.TrackID)
	if id == "" {
		id = strings.TrimSpace(c.resolvedID)
	}
	if id == "" && c.hasSample {
		id = strings.TrimSpace(c.sampleTrack.ID)
	}
	if id == "" {
		id = strings.TrimSpace(c.opts.Link)
	}
	if id == "" {
		c.skip("source.meta", "没有样例曲目 ID（可通过 --track-id 或 --link 指定）")
		return
	}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/source/meta", url.Values{"id": {id}}, nil, "", nil, c.capabilityTimeout(plugin.CapSourceMeta), false)
	if err != nil {
		c.fail("source.meta", "请求失败："+err.Error(), "")
		return
	}
	if res.Status == http.StatusNotFound {
		if _, _, ok := parseProtocolError(res.Body); ok {
			c.warn("source.meta", fmt.Sprintf("样例曲目 %q 返回 404 not_found（可用 --track-id 指定有效 ID）", id), "")
			return
		}
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("source.meta", res, "")
		return
	}
	var t plugin.Track
	if err := json.Unmarshal(res.Body, &t); err != nil {
		c.fail("source.meta", "响应不是合法 Track JSON："+err.Error(), truncate(string(res.Body), 500))
		return
	}
	if issues := validateTrack(t); len(issues) > 0 {
		c.fail("source.meta", "Track 字段错误："+strings.Join(issues, "、"), "")
		return
	}
	c.metaTrack = t
	c.hasMeta = true
	if t.Duration <= 0 {
		c.warn("source.meta", fmt.Sprintf("id=%s title=%s，但 duration<=0（核心会过滤无正数时长的结果）", t.ID, t.Title), "")
		return
	}
	c.pass("source.meta", fmt.Sprintf("id=%s title=%s artist=%s duration=%d", t.ID, t.Title, t.Artist, t.Duration), "")
}

func isAudioContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	switch ct {
	case "audio/webm", "video/webm", "audio/mpeg", "audio/mp3", "audio/ogg", "application/ogg",
		"audio/flac", "audio/x-flac", "audio/wav", "audio/x-wav", "audio/wave",
		"audio/mp4", "audio/aac", "video/mp4", "audio/aiff", "audio/x-aiff",
		"audio/dsf", "audio/x-dsf", "audio/dff", "audio/x-dsd", "audio/x-ape",
		"audio/wma", "audio/x-wma", "audio/x-ms-wma", "audio/opus":
		return true
	}
	return strings.HasPrefix(ct, "audio/")
}

func (c *checker) checkSourceStream(ctx context.Context) {
	id, source := c.sampleTrackID()
	if id == "" {
		c.skip("source.stream", "没有样例曲目 ID（可通过 --track-id 或 --link 指定）")
		return
	}
	headers := map[string]string{"Range": "bytes=0-0"}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/source/stream",
		url.Values{"id": {id}}, nil, "", headers, c.capabilityTimeout(plugin.CapSourceStream), true)
	if err != nil {
		c.fail("source.stream", "请求失败："+err.Error(), "")
		return
	}
	if res.Status == http.StatusNotFound {
		if _, _, ok := parseProtocolError(res.Body); ok {
			c.warn("source.stream", fmt.Sprintf("样例曲目 %q（来自 %s）返回 404 not_found（可用 --track-id 指定有效 ID）", id, source), "")
			return
		}
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("source.stream", res, "")
		return
	}
	var failures, warnings []string
	if res.Status != http.StatusOK && res.Status != http.StatusPartialContent {
		failures = append(failures, fmt.Sprintf("HTTP 状态应为 200 或 206，实际 %d", res.Status))
	}
	if res.Status == http.StatusOK {
		warnings = append(warnings, "未支持 Range（bytes=0-0 返回 200；强烈建议返回 206 + Content-Range）")
	}
	if res.Status == http.StatusPartialContent && strings.TrimSpace(res.Header.Get("Content-Range")) == "" {
		warnings = append(warnings, "206 响应缺少 Content-Range 头")
	}
	ct := strings.TrimSpace(res.Header.Get("Content-Type"))
	lowerCT := strings.ToLower(strings.Split(ct, ";")[0])
	if ct == "" {
		warnings = append(warnings, "缺少 Content-Type 头")
	} else if !isAudioContentType(ct) {
		if lowerCT == "application/octet-stream" {
			warnings = append(warnings, "Content-Type 为 application/octet-stream，建议使用具体 audio/* 类型")
		} else {
			failures = append(failures, fmt.Sprintf("Content-Type=%q 不是音频类型", ct))
		}
	}
	if len(res.Body) == 0 {
		failures = append(failures, "响应体为空（Range: bytes=0-0 应至少返回 1 字节）")
	}
	if len(failures) > 0 {
		c.fail("source.stream", fmt.Sprintf("id=%s 响应不符合协议（来自 %s）", id, source), strings.Join(append(failures, warnings...), "\n"))
		return
	}
	msg := fmt.Sprintf("HTTP %d Content-Type=%q 首包=%dB（id 来自 %s）", res.Status, ct, len(res.Body), source)
	if len(warnings) > 0 {
		c.warn("source.stream", msg, strings.Join(warnings, "\n"))
		return
	}
	c.pass("source.stream", msg, "")
}

func validateImage(data []byte, contentType string) (format string, width, height int, err error) {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if ct == "" {
		return "", 0, 0, errors.New("缺少 Content-Type 头")
	}
	if !strings.HasPrefix(ct, "image/") {
		return "", 0, 0, fmt.Errorf("Content-Type=%q，应为 image/* 类型", ct)
	}
	if len(data) == 0 {
		return "", 0, 0, errors.New("图片响应体为空")
	}
	if cfg, name, derr := image.DecodeConfig(bytes.NewReader(data)); derr == nil {
		return name, cfg.Width, cfg.Height, nil
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "webp", 0, 0, nil
	}
	return "", 0, 0, fmt.Errorf("无法解析图片（Content-Type=%s）", ct)
}

func (c *checker) checkSourceThumbnail(ctx context.Context) {
	id, source := c.sampleTrackID()
	if id == "" {
		c.skip("source.thumbnail", "没有样例曲目 ID（可通过 --track-id 或 --link 指定）")
		return
	}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/source/thumbnail",
		url.Values{"id": {id}}, nil, "", nil, c.capabilityTimeout(plugin.CapSourceThumbnail), false)
	if err != nil {
		c.fail("source.thumbnail", "请求失败："+err.Error(), "")
		return
	}
	if res.Status == http.StatusNotFound {
		if _, _, ok := parseProtocolError(res.Body); ok {
			c.warn("source.thumbnail", fmt.Sprintf("样例曲目 %q（来自 %s）返回 404 not_found（可用 --track-id 指定有封面的曲目）", id, source), "")
			return
		}
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("source.thumbnail", res, "")
		return
	}
	format, w, h, err := validateImage(res.Body, res.Header.Get("Content-Type"))
	if err != nil {
		c.fail("source.thumbnail", err.Error(), "")
		return
	}
	c.pass("source.thumbnail", fmt.Sprintf("format=%s %dx%d bytes=%d", format, w, h, len(res.Body)), "")
}

func validateLyricsResult(r plugin.LyricsResult) (issues []string, warnings []string) {
	if strings.TrimSpace(r.Content) == "" {
		warnings = append(warnings, "content 为空（核心会过滤）")
	}
	format := strings.ToLower(strings.TrimSpace(r.Format))
	if format != "lrc" && format != "text" {
		issues = append(issues, fmt.Sprintf("format=%q，应为 lrc 或 text", r.Format))
	}
	if r.Synced && format == "lrc" && !strings.Contains(r.Content, "[") {
		warnings = append(warnings, "synced=true 但 content 中未发现 LRC 时间轴")
	}
	return issues, warnings
}

func (c *checker) checkSourceLyrics(ctx context.Context) {
	id, source := c.sampleTrackID()
	if id == "" {
		c.skip("source.lyrics", "没有样例曲目 ID（可通过 --track-id 或 --link 指定）")
		return
	}
	q := url.Values{"id": {id}, "song_id": {"check-song"}}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/source/lyrics",
		q, nil, "", nil, c.capabilityTimeout(plugin.CapSourceLyrics), false)
	if err != nil {
		c.fail("source.lyrics", "请求失败："+err.Error(), "")
		return
	}
	if res.Status == http.StatusNotFound {
		if _, _, ok := parseProtocolError(res.Body); ok {
			c.warn("source.lyrics", fmt.Sprintf("样例曲目 %q（来自 %s）返回 404 not_found（可用 --track-id 指定有歌词的曲目）", id, source), "")
			return
		}
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("source.lyrics", res, "")
		return
	}
	var out plugin.LyricsResult
	if err := json.Unmarshal(res.Body, &out); err != nil {
		c.fail("source.lyrics", "响应不是合法 LyricsResult JSON："+err.Error(), truncate(string(res.Body), 500))
		return
	}
	issues, warnings := validateLyricsResult(out)
	if len(issues) > 0 {
		c.fail("source.lyrics", strings.Join(issues, "；"), "")
		return
	}
	msg := fmt.Sprintf("format=%s synced=%v content=%d 字符", out.Format, out.Synced, len(out.Content))
	if len(warnings) > 0 {
		c.warn("source.lyrics", msg, strings.Join(warnings, "\n"))
		return
	}
	c.pass("source.lyrics", msg, "")
}

func (c *checker) checkLyricsSearch(ctx context.Context) {
	title, artist, album, duration := c.sampleQuery()
	q := url.Values{"title": {title}, "artist": {artist}, "album": {album}, "limit": {strconv.Itoa(c.opts.Limit)}}
	if duration > 0 {
		q.Set("duration", strconv.Itoa(duration))
	}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/lyrics/search", q, nil, "", nil, c.capabilityTimeout(plugin.CapLyricsSearch), false)
	if err != nil {
		c.fail("lyrics.search", "请求失败："+err.Error(), "")
		return
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("lyrics.search", res, "")
		return
	}
	var results []plugin.LyricsResult
	if err := decodeObjectField(res.Body, "results", &results); err != nil {
		c.fail("lyrics.search", err.Error(), truncate(string(res.Body), 500))
		return
	}
	if len(results) == 0 {
		c.warn("lyrics.search", fmt.Sprintf("返回 0 条结果（title=%q artist=%q；可用 --title/--artist 指定样例）", title, artist), "")
		return
	}
	var formatIssues, warnings []string
	nonEmpty := 0
	for i, r := range results {
		issues, warns := validateLyricsResult(r)
		for _, s := range issues {
			formatIssues = append(formatIssues, fmt.Sprintf("results[%d]: %s", i, s))
		}
		for _, s := range warns {
			warnings = append(warnings, fmt.Sprintf("results[%d]: %s", i, s))
		}
		if strings.TrimSpace(r.Content) != "" {
			nonEmpty++
		}
	}
	if nonEmpty == 0 {
		c.fail("lyrics.search", "所有结果 content 都为空", "")
		return
	}
	if len(formatIssues) > 0 {
		c.fail("lyrics.search", "结果字段不符合协议", strings.Join(formatIssues, "\n"))
		return
	}
	if len(warnings) > 0 {
		c.warn("lyrics.search", fmt.Sprintf("results=%d 非空=%d", len(results), nonEmpty), strings.Join(warnings, "\n"))
		return
	}
	c.pass("lyrics.search", fmt.Sprintf("results=%d 非空=%d（title=%q artist=%q）", len(results), nonEmpty, title, artist), "")
}

func (c *checker) checkMetadataSearch(ctx context.Context) {
	title, artist, album, duration := c.sampleQuery()
	q := url.Values{"title": {title}, "artist": {artist}, "album": {album}, "limit": {strconv.Itoa(c.opts.Limit)}}
	if duration > 0 {
		q.Set("duration", strconv.Itoa(duration))
	}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/metadata/search", q, nil, "", nil, c.capabilityTimeout(plugin.CapMetadataSearch), false)
	if err != nil {
		c.fail("metadata.search", "请求失败："+err.Error(), "")
		return
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("metadata.search", res, "")
		return
	}
	var results []plugin.MetadataResult
	if err := decodeObjectField(res.Body, "results", &results); err != nil {
		c.fail("metadata.search", err.Error(), truncate(string(res.Body), 500))
		return
	}
	if len(results) == 0 {
		c.warn("metadata.search", fmt.Sprintf("返回 0 条结果（title=%q artist=%q；可用 --title/--artist 指定样例）", title, artist), "")
		return
	}
	var issues []string
	for i, r := range results {
		if strings.TrimSpace(r.Title) == "" {
			issues = append(issues, fmt.Sprintf("results[%d]: 缺少 title", i))
		}
		if strings.TrimSpace(r.Artist) == "" {
			issues = append(issues, fmt.Sprintf("results[%d]: 缺少 artist", i))
		}
	}
	if len(issues) > 0 {
		c.fail("metadata.search", "结果字段不符合协议", strings.Join(issues, "\n"))
		return
	}
	c.pass("metadata.search", fmt.Sprintf("results=%d（title=%q artist=%q）", len(results), title, artist), "")
}

func (c *checker) checkLyricsGenerate(ctx context.Context) {
	path := strings.TrimSpace(c.opts.AudioPath)
	if path == "" {
		c.skip("lyrics.generate", "未提供 --audio <音频文件>，跳过生成测试")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		c.fail("lyrics.generate", "无法打开音频文件："+err.Error(), "")
		return
	}
	defer f.Close()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("audio", "audio")
	if err != nil {
		c.fail("lyrics.generate", "构造 multipart 失败："+err.Error(), "")
		return
	}
	if _, err := io.Copy(part, f); err != nil {
		c.fail("lyrics.generate", "读取音频文件失败："+err.Error(), "")
		return
	}
	title, artist, _, _ := c.sampleQuery()
	for k, v := range map[string]string{"title": title, "artist": artist, "song_id": "check-song"} {
		if v != "" {
			if err := mw.WriteField(k, v); err != nil {
				c.fail("lyrics.generate", "构造 multipart 失败："+err.Error(), "")
				return
			}
		}
	}
	if err := mw.Close(); err != nil {
		c.fail("lyrics.generate", "构造 multipart 失败："+err.Error(), "")
		return
	}
	res, err := c.capabilityRequest(ctx, http.MethodPost, "/v1/lyrics/generate", nil, buf.Bytes(), mw.FormDataContentType(), nil, c.capabilityTimeout(plugin.CapLyricsGenerate), false)
	if err != nil {
		c.fail("lyrics.generate", "请求失败："+err.Error(), "")
		return
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("lyrics.generate", res, "")
		return
	}
	var out plugin.LyricsResult
	if err := json.Unmarshal(res.Body, &out); err != nil {
		c.fail("lyrics.generate", "响应不是合法 LyricsResult JSON："+err.Error(), truncate(string(res.Body), 500))
		return
	}
	issues, warnings := validateLyricsResult(out)
	if len(issues) > 0 {
		c.fail("lyrics.generate", strings.Join(issues, "；"), "")
		return
	}
	if strings.TrimSpace(out.Content) == "" {
		c.fail("lyrics.generate", "返回的 content 为空", "")
		return
	}
	msg := fmt.Sprintf("format=%s synced=%v content=%d 字符", out.Format, out.Synced, len(out.Content))
	if len(warnings) > 0 {
		c.warn("lyrics.generate", msg, strings.Join(warnings, "\n"))
		return
	}
	c.pass("lyrics.generate", msg, "")
}

func (c *checker) checkArtistAvatar(ctx context.Context) {
	_, artist, _, _ := c.sampleQuery()
	name := strings.TrimSpace(c.opts.Artist)
	if name == "" && c.hasSample {
		name = strings.TrimSpace(c.sampleTrack.Artist)
	}
	if name == "" && c.hasMeta {
		name = strings.TrimSpace(c.metaTrack.Artist)
	}
	if name == "" {
		name = artist
	}
	q := url.Values{"name": {name}}
	if len(c.opts.Aliases) > 0 {
		q.Set("aliases", strings.Join(c.opts.Aliases, ","))
	}
	res, err := c.capabilityRequest(ctx, http.MethodGet, "/v1/artist/avatar", q, nil, "", nil, c.capabilityTimeout(plugin.CapArtistAvatar), false)
	if err != nil {
		c.fail("artist.avatar", "请求失败："+err.Error(), "")
		return
	}
	if res.Status == http.StatusNotFound {
		if _, _, ok := parseProtocolError(res.Body); ok {
			c.warn("artist.avatar", fmt.Sprintf("样例歌手 %q 返回 404 not_found（可传 --artist 指定已知歌手）", name), "")
			return
		}
	}
	if res.Status < 200 || res.Status >= 300 {
		c.failWithResponse("artist.avatar", res, "")
		return
	}
	format, w, h, err := validateImage(res.Body, res.Header.Get("Content-Type"))
	if err != nil {
		c.fail("artist.avatar", err.Error(), "")
		return
	}
	var warnings []string
	if w > 0 && h > 0 {
		if w < 64 || h < 64 || w > 2048 || h > 2048 {
			warnings = append(warnings, fmt.Sprintf("尺寸 %dx%d 超出建议范围 64~2048", w, h))
		}
		if w != h {
			warnings = append(warnings, fmt.Sprintf("建议使用正方形头像（实际 %dx%d）", w, h))
		}
	}
	msg := fmt.Sprintf("name=%q format=%s %dx%d bytes=%d", name, format, w, h, len(res.Body))
	if len(warnings) > 0 {
		c.warn("artist.avatar", msg, strings.Join(warnings, "\n"))
		return
	}
	c.pass("artist.avatar", msg, "")
}

type uninitProbe struct {
	capability string
	method     string
	path       string
	query      url.Values
	probe      bool
}

func (c *checker) probeUninitialized(ctx context.Context) {
	var probes []uninitProbe
	if c.manifest.Has(plugin.CapSourceSearch) {
		probes = append(probes, uninitProbe{plugin.CapSourceSearch, http.MethodGet, "/v1/source/search",
			url.Values{"q": {c.opts.Query}, "limit": {"1"}}, false})
	}
	if c.manifest.Has(plugin.CapSourceResolve) {
		link := strings.TrimSpace(c.opts.Link)
		if link == "" {
			link = "https://example.com/test"
		}
		probes = append(probes, uninitProbe{plugin.CapSourceResolve, http.MethodGet, "/v1/source/resolve",
			url.Values{"url": {link}}, false})
	}
	if c.manifest.Has(plugin.CapSourceMeta) {
		probes = append(probes, uninitProbe{plugin.CapSourceMeta, http.MethodGet, "/v1/source/meta",
			url.Values{"id": {"test"}}, false})
	}
	if c.manifest.Has(plugin.CapSourceStream) {
		probes = append(probes, uninitProbe{plugin.CapSourceStream, http.MethodGet, "/v1/source/stream",
			url.Values{"id": {"test"}}, true})
	}
	if c.manifest.Has(plugin.CapSourceThumbnail) {
		probes = append(probes, uninitProbe{plugin.CapSourceThumbnail, http.MethodGet, "/v1/source/thumbnail",
			url.Values{"id": {"test"}}, false})
	}
	if c.manifest.Has(plugin.CapSourceLyrics) {
		probes = append(probes, uninitProbe{plugin.CapSourceLyrics, http.MethodGet, "/v1/source/lyrics",
			url.Values{"id": {"test"}}, false})
	}
	if c.manifest.Has(plugin.CapLyricsSearch) {
		probes = append(probes, uninitProbe{plugin.CapLyricsSearch, http.MethodGet, "/v1/lyrics/search",
			url.Values{"title": {"test"}, "artist": {"test"}, "limit": {"1"}}, false})
	}
	if c.manifest.Has(plugin.CapMetadataSearch) {
		probes = append(probes, uninitProbe{plugin.CapMetadataSearch, http.MethodGet, "/v1/metadata/search",
			url.Values{"title": {"test"}, "artist": {"test"}, "limit": {"1"}}, false})
	}
	if c.manifest.Has(plugin.CapArtistAvatar) {
		probes = append(probes, uninitProbe{plugin.CapArtistAvatar, http.MethodGet, "/v1/artist/avatar",
			url.Values{"name": {"test"}}, false})
	}
	if c.manifest.Has(plugin.CapLyricsGenerate) {
		// Check initialization before parsing or uploading any audio.
		probes = append(probes, uninitProbe{plugin.CapLyricsGenerate, http.MethodPost, "/v1/lyrics/generate", nil, false})
	}
	if len(probes) == 0 {
		c.skip("uninitialized_contract", "没有可探测的能力端点")
		return
	}
	for _, p := range probes {
		name := p.capability + "_uninitialized"
		run := c.do
		if p.probe {
			run = c.doProbe
		}
		res, err := run(ctx, 10*time.Second, c.buildRequest(p.method, p.path, p.query, nil, "", nil, true))
		if err != nil {
			c.fail(name, "请求失败："+err.Error(), "")
			continue
		}
		if res.Status == http.StatusPreconditionRequired {
			code, _, ok := parseProtocolError(res.Body)
			if ok && code == plugin.CodeNotInitialized {
				c.pass(name, "未初始化时返回 HTTP 428 not_initialized", "")
			} else {
				c.fail(name, "返回 428 但错误体不符合协议（需 code=not_initialized）", errorDetail(res))
			}
			continue
		}
		if res.Status >= 200 && res.Status < 300 {
			c.fail(name, "未注入配置时能力端点仍返回成功（应返回 428 not_initialized）", "")
			continue
		}
		c.fail(name, fmt.Sprintf("未初始化时应返回 HTTP 428 not_initialized，实际：%s", errorDetail(res)), "")
	}
}
