// Package plugincheck implements a protocol consistency checker for Mingyu
// plugins. It exercises manifest, health, init/config_schema and every declared
// capability the way the core does and reports actionable problems.
package plugincheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/plugin"
)

const maxBodyBytes = 16 << 20

// Options configures one plugin check run.
type Options struct {
	BaseURL   string
	Token     string
	Config    map[string]any
	Query     string
	TrackID   string
	Link      string
	Title     string
	Artist    string
	Album     string
	Duration  int
	Aliases   []string
	AudioPath string
	Limit     int
	Timeout   time.Duration
}

// CheckResult is one check outcome.
type CheckResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // pass | warn | fail | skip
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

// Summary aggregates check outcomes.
type Summary struct {
	Pass int `json:"pass"`
	Warn int `json:"warn"`
	Fail int `json:"fail"`
	Skip int `json:"skip"`
}

// Report is the complete result of a check run.
type Report struct {
	BaseURL  string        `json:"baseUrl"`
	PluginID string        `json:"pluginId,omitempty"`
	Label    string        `json:"label,omitempty"`
	Checks   []CheckResult `json:"checks"`
	Summary  Summary       `json:"summary"`
}

// String renders a human-readable report.
func (r *Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Mingyu plugin check: %s\n", r.BaseURL)
	if r.PluginID != "" {
		fmt.Fprintf(&b, "plugin: %s (%s)\n", r.PluginID, r.Label)
	}
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "[%s] %s: %s\n", strings.ToUpper(c.Status), c.Name, c.Message)
		if c.Detail != "" {
			for _, line := range strings.Split(strings.TrimSpace(c.Detail), "\n") {
				fmt.Fprintf(&b, "       %s\n", line)
			}
		}
	}
	fmt.Fprintf(&b, "Summary: pass=%d warn=%d fail=%d skip=%d\n",
		r.Summary.Pass, r.Summary.Warn, r.Summary.Fail, r.Summary.Skip)
	return b.String()
}

type checker struct {
	opts    Options
	baseURL string
	client  *http.Client
	report  *Report

	manifest     plugin.Manifest
	healthUninit bool

	effectiveConfig map[string]any
	initReady       bool
	initSucceeded   bool
	autoReinitWarn  bool

	sampleTrack plugin.Track
	hasSample   bool
	metaTrack   plugin.Track
	hasMeta     bool
	resolvedID  string
}

func (r *Report) add(name, status, message, detail string) {
	r.Checks = append(r.Checks, CheckResult{
		Name: name, Status: status, Message: message, Detail: detail,
	})
	switch status {
	case "pass":
		r.Summary.Pass++
	case "warn":
		r.Summary.Warn++
	case "fail":
		r.Summary.Fail++
	case "skip":
		r.Summary.Skip++
	}
}

func (c *checker) pass(name, message, detail string) { c.report.add(name, "pass", message, detail) }
func (c *checker) warn(name, message, detail string) { c.report.add(name, "warn", message, detail) }
func (c *checker) fail(name, message, detail string) { c.report.add(name, "fail", message, detail) }
func (c *checker) skip(name, message string)         { c.report.add(name, "skip", message, "") }

// NormalizeBaseURL applies the same base URL rules as the core admin UI.
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("缺少插件地址")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("插件地址必须是 http(s) URL")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("插件地址不能包含查询参数或 fragment")
	}
	basePath := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(strings.ToLower(basePath), "/v1") {
		return "", errors.New("插件地址不要包含 /v1，请填写 /v1 之前的基础地址")
	}
	u.Path = basePath
	return strings.TrimRight(u.String(), "/"), nil
}

// Run performs the full consistency check.
func Run(ctx context.Context, opts Options) *Report {
	if opts.Limit <= 0 {
		opts.Limit = 5
	}
	if strings.TrimSpace(opts.Query) == "" {
		opts.Query = "test"
	}
	rep := &Report{Checks: []CheckResult{}}
	base, err := NormalizeBaseURL(opts.BaseURL)
	if err != nil {
		rep.add("base_url", "fail", err.Error(), "")
		return rep
	}
	rep.BaseURL = base
	c := &checker{
		opts:    opts,
		baseURL: base,
		client:  &http.Client{},
		report:  rep,
	}
	if !c.checkManifest(ctx) {
		return rep
	}
	c.checkHealth(ctx)
	if c.healthUninit {
		c.probeUninitialized(ctx)
	} else if c.manifest.HasConfigSchema() {
		c.skip("uninitialized_contract", "未观察到 uninitialized；请使用刚启动的实例检查 428")
	}
	c.prepareConfig(ctx)
	if !c.healthUninit || c.initSucceeded {
		c.checkCapabilities(ctx)
	}
	return rep
}

func (c *checker) urlFor(path string, query url.Values) string {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

func (c *checker) buildRequest(method, path string, query url.Values, payload []byte, contentType string, headers map[string]string, withAuth bool) func() (*http.Request, error) {
	return func() (*http.Request, error) {
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequest(method, c.urlFor(path, query), body)
		if err != nil {
			return nil, err
		}
		if withAuth && c.opts.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.opts.Token)
		}
		if payload != nil && contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}
}

type httpResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

func (c *checker) do(ctx context.Context, timeout time.Duration, build func() (*http.Request, error)) (*httpResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := build()
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req.WithContext(reqCtx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	truncated := len(data) > maxBodyBytes
	if truncated {
		data = data[:maxBodyBytes]
	}
	return &httpResponse{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

func (c *checker) doProbe(ctx context.Context, timeout time.Duration, build func() (*http.Request, error)) (*httpResponse, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := build()
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req.WithContext(reqCtx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return &httpResponse{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	return &httpResponse{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

func (c *checker) get(ctx context.Context, path string, query url.Values, timeout time.Duration, withAuth bool) (*httpResponse, error) {
	return c.do(ctx, timeout, c.buildRequest(http.MethodGet, path, query, nil, "", nil, withAuth))
}

type protocolErrorEnvelope struct {
	Error *struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields,omitempty"`
	} `json:"error"`
}

func parseProtocolError(body []byte) (code, message string, ok bool) {
	var env protocolErrorEnvelope
	if err := json.Unmarshal(body, &env); err != nil || env.Error == nil || strings.TrimSpace(env.Error.Code) == "" {
		return "", "", false
	}
	return env.Error.Code, env.Error.Message, true
}

func errorDetail(res *httpResponse) string {
	code, message, ok := parseProtocolError(res.Body)
	if ok {
		return fmt.Sprintf("HTTP %d %s: %s", res.Status, code, message)
	}
	snippet := strings.TrimSpace(string(res.Body))
	if len(snippet) > 240 {
		snippet = snippet[:240] + "…"
	}
	return fmt.Sprintf("HTTP %d，错误响应不是协议约定的 {\"error\":{\"code\",\"message\"}} 格式：%s", res.Status, snippet)
}

func (c *checker) failWithResponse(name string, res *httpResponse, prefix string) {
	msg := errorDetail(res)
	if prefix != "" {
		c.fail(name, prefix+"："+msg, "")
		return
	}
	c.fail(name, msg, "")
}

var knownCapabilities = map[string]bool{
	plugin.CapSourceSearch:    true,
	plugin.CapSourceMeta:      true,
	plugin.CapSourceResolve:   true,
	plugin.CapSourceStream:    true,
	plugin.CapSourceLyrics:    true,
	plugin.CapSourceThumbnail: true,
	plugin.CapLyricsSearch:    true,
	plugin.CapLyricsGenerate:  true,
	plugin.CapMetadataSearch:  true,
	plugin.CapArtistAvatar:    true,
}

func (c *checker) checkManifest(ctx context.Context) bool {
	res, err := c.get(ctx, "/v1/manifest", nil, 10*time.Second, true)
	if err != nil {
		c.fail("manifest", "请求 /v1/manifest 失败："+err.Error(), "")
		return false
	}
	if res.Status < 200 || res.Status >= 300 {
		c.fail("manifest", errorDetail(res), "")
		return false
	}
	var m plugin.Manifest
	if err := json.Unmarshal(res.Body, &m); err != nil {
		c.fail("manifest", "响应不是合法 manifest JSON："+err.Error(), truncate(string(res.Body), 500))
		return false
	}
	if err := plugin.ValidateManifest(m); err != nil {
		c.fail("manifest", "manifest 校验失败："+err.Error(), "")
		return false
	}
	c.manifest = m
	c.report.PluginID = m.ID
	c.report.Label = m.Label
	c.pass("manifest", fmt.Sprintf("id=%s label=%s prefix=%s capabilities=%d config_schema=%d",
		m.ID, m.Label, m.Prefix, len(m.Capabilities), len(m.ConfigSchema)), "")

	// Additional semantic consistency checks.
	var capWarnings []string
	seenCaps := map[string]bool{}
	for _, cap := range m.Capabilities {
		if !knownCapabilities[cap] {
			capWarnings = append(capWarnings, fmt.Sprintf("未知能力 %q（核心会忽略）", cap))
		}
		if seenCaps[cap] {
			capWarnings = append(capWarnings, fmt.Sprintf("能力 %q 重复声明", cap))
		}
		seenCaps[cap] = true
	}
	if len(capWarnings) > 0 {
		c.warn("capabilities", strings.Join(capWarnings, "；"), "")
	}
	if len(m.URLPatterns) > 0 && !m.Has(plugin.CapSourceMeta) {
		c.fail("manifest_consistency", "声明了 url_patterns 但未声明 source.meta；链接路由必须实现 source.meta", "")
	} else if (m.Has(plugin.CapSourceSearch) || m.Has(plugin.CapSourceStream)) && !m.Has(plugin.CapSourceMeta) {
		c.warn("manifest_consistency", "声明了 source.search / source.stream 但未声明 source.meta；核心播放和详情依赖 source.meta", "")
	} else {
		c.pass("manifest_consistency", "能力与 url_patterns 组合一致", "")
	}

	if c.opts.Token != "" {
		unauth, err := c.get(ctx, "/v1/manifest", nil, 10*time.Second, false)
		if err != nil {
			c.warn("auth", "未携带 token 请求 /v1/manifest 失败："+err.Error(), "")
		} else if unauth.Status >= 200 && unauth.Status < 300 {
			c.warn("auth", "未携带 token 也能访问 /v1/manifest；配置 token 时 /v1/* 应校验 Authorization: Bearer <token>", "")
		} else {
			code, _, ok := parseProtocolError(unauth.Body)
			if unauth.Status == http.StatusForbidden && ok && code == plugin.CodeInvalidToken {
				c.pass("auth", "未携带 token 时返回 403 invalid_token", "")
			} else {
				c.warn("auth", fmt.Sprintf("未携带 token 时建议返回 403 invalid_token，实际 HTTP %d %s", unauth.Status, code), "")
			}
		}
	}
	return true
}

func (c *checker) checkHealth(ctx context.Context) {
	withAuth := c.opts.Token != ""
	res, err := c.get(ctx, "/v1/health", nil, 5*time.Second, withAuth)
	if err != nil {
		c.fail("health", "请求 /v1/health 失败："+err.Error(), "")
	} else if res.Status != http.StatusOK {
		c.failWithResponse("health", res, "")
	} else {
		var h plugin.HealthResult
		if err := json.Unmarshal(res.Body, &h); err != nil {
			c.fail("health", "响应不是合法 JSON："+err.Error(), truncate(string(res.Body), 500))
		} else if h.OK {
			msg := "ok"
			if h.Version != "" {
				msg += " version=" + h.Version
			}
			c.pass("health", msg, "")
		} else if h.Reason == plugin.HealthReasonUninitialized {
			c.healthUninit = true
			if len(c.manifest.ConfigSchema) > 0 {
				_, missing := plugin.EffectiveConfig(c.manifest.ConfigSchema, c.opts.Config)
				if len(missing) == 0 {
					c.pass("health", "uninitialized（将使用提供的配置通过 /v1/init 初始化并复查）", "")
				} else {
					c.warn("health", "uninitialized（插件等待核心通过 /v1/init 注入配置；缺少："+strings.Join(missing, "、")+"）", "")
				}
			} else {
				c.fail("health", "报告 uninitialized 但 manifest 未声明 config_schema；核心会一直把插件标记为待配置", "")
			}
		} else {
			msg := strings.TrimSpace(h.Message)
			if msg == "" {
				msg = "ok=false"
			}
			c.fail("health", fmt.Sprintf("健康检查失败：reason=%s message=%s", h.Reason, msg), "")
		}
	}

	// The protocol expects health probes to work without credentials.
	if withAuth {
		probe, perr := c.get(ctx, "/v1/health", nil, 5*time.Second, false)
		if perr != nil {
			c.warn("health_probe", "未携带 token 请求 /v1/health 失败："+perr.Error(), "")
		} else if probe.Status == http.StatusOK {
			var h plugin.HealthResult
			if err := json.Unmarshal(probe.Body, &h); err != nil {
				c.warn("health_probe", "未携带 token 的 /v1/health 返回非 JSON 响应（容器探针可能失败）", truncate(string(probe.Body), 200))
			} else {
				c.pass("health_probe", "未携带 token 也可访问 /v1/health", "")
			}
		} else {
			c.warn("health_probe", fmt.Sprintf("未携带 token 请求 /v1/health 返回 HTTP %d（容器/平台探针可能失败；核心健康检查会携带 token）", probe.Status), "")
		}
	}
}

func (c *checker) prepareConfig(ctx context.Context) {
	schema := c.manifest.ConfigSchema
	if len(schema) == 0 {
		if len(c.opts.Config) > 0 {
			c.warn("config", "插件未声明 config_schema，--config 被忽略（该插件应通过部署配置/环境变量自行配置）", "")
		} else {
			c.pass("config", "未声明 config_schema（由插件自行配置）", "")
		}
		return
	}
	if len(c.opts.Config) > 0 {
		known := map[string]bool{}
		for _, f := range schema {
			known[f.Key] = true
		}
		var unknown []string
		for k := range c.opts.Config {
			if !known[k] {
				unknown = append(unknown, k)
			}
		}
		if len(unknown) > 0 {
			sortStrings(unknown)
			c.warn("config", "以下字段不在 config_schema 中，将被核心忽略："+strings.Join(unknown, ", "), "")
		}
	}
	_, missing := plugin.EffectiveConfig(schema, c.opts.Config)
	if len(missing) > 0 {
		// Distinguish invalid provided values from genuinely missing fields.
		if _, err := plugin.ApplyConfigInput(schema, nil, c.opts.Config); err != nil &&
			!strings.Contains(err.Error(), "缺少必填配置") {
			c.fail("config", "提供的配置不符合 config_schema："+err.Error(), "")
			return
		}
		c.warn("config", fmt.Sprintf("配置不完整，缺少必填项：%s；可通过 --config 提供后测试 /v1/init 与能力端点",
			strings.Join(missing, "、")), "")
		return
	}
	normalized, err := plugin.ApplyConfigInput(schema, nil, c.opts.Config)
	if err != nil {
		c.fail("config", "提供的配置不符合 config_schema："+err.Error(), "")
		return
	}
	c.effectiveConfig = normalized
	c.initReady = true
	fields := make([]string, 0, len(normalized))
	for k := range normalized {
		fields = append(fields, k)
	}
	sortStrings(fields)
	c.pass("config", fmt.Sprintf("配置完整（字段：%s）", strings.Join(fields, ", ")), "")
	c.checkInit(ctx)
}

func (c *checker) initRequest(ctx context.Context, values map[string]any) (*httpResponse, error) {
	payload, err := json.Marshal(map[string]any{"config": values})
	if err != nil {
		return nil, err
	}
	return c.do(ctx, 10*time.Second, c.buildRequest(http.MethodPost, "/v1/init", nil, payload, "application/json", nil, true))
}

func (c *checker) callInit(ctx context.Context, values map[string]any) error {
	res, err := c.initRequest(ctx, values)
	if err != nil {
		return err
	}
	if res.Status < 200 || res.Status >= 300 {
		var parsed protocolErrorEnvelope
		if json.Unmarshal(res.Body, &parsed) == nil && parsed.Error != nil && parsed.Error.Code != "" {
			detail := fmt.Sprintf("HTTP %d %s: %s", res.Status, parsed.Error.Code, parsed.Error.Message)
			if len(parsed.Error.Fields) > 0 {
				detail += " fields=" + formatMap(parsed.Error.Fields)
			}
			return errors.New(detail)
		}
		return fmt.Errorf("HTTP %d %s", res.Status, truncate(string(res.Body), 200))
	}
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(res.Body, &body); err != nil {
		return fmt.Errorf("响应不是合法 JSON：%w", err)
	}
	if !body.OK {
		return errors.New("返回 ok=false")
	}
	return nil
}

func (c *checker) checkInit(ctx context.Context) {
	if err := c.callInit(ctx, c.effectiveConfig); err != nil {
		c.fail("init", "POST /v1/init 失败："+err.Error(), "")
		return
	}
	c.initSucceeded = true
	c.pass("init", "POST /v1/init 成功", "")
	if err := c.callInit(ctx, c.effectiveConfig); err != nil {
		c.fail("init_idempotent", "重复调用 POST /v1/init 失败："+err.Error(), "")
	} else {
		c.pass("init_idempotent", "重复调用 POST /v1/init 成功（幂等）", "")
	}
	res, err := c.get(ctx, "/v1/health", nil, 5*time.Second, c.opts.Token != "")
	if err != nil {
		c.fail("health_after_init", "init 后健康检查请求失败："+err.Error(), "")
		return
	}
	if res.Status != http.StatusOK {
		c.failWithResponse("health_after_init", res, "init 后健康检查失败")
		return
	}
	var h plugin.HealthResult
	if err := json.Unmarshal(res.Body, &h); err != nil {
		c.fail("health_after_init", "init 后健康检查响应不是合法 JSON："+err.Error(), "")
		return
	}
	if !h.OK {
		msg := h.Message
		if msg == "" {
			msg = h.Reason
		}
		c.fail("health_after_init", fmt.Sprintf("init 后健康检查仍失败：ok=false reason=%s message=%s", h.Reason, msg), "")
		return
	}
	c.pass("health_after_init", "init 后健康检查正常", "")
}

func (c *checker) capabilityTimeout(capability string) time.Duration {
	if c.opts.Timeout > 0 {
		return c.opts.Timeout
	}
	switch capability {
	case plugin.CapLyricsGenerate:
		return 10 * time.Minute
	case plugin.CapMetadataSearch, plugin.CapArtistAvatar:
		return 10 * time.Second
	case plugin.CapSourceStream:
		return 20 * time.Second
	default:
		return 15 * time.Second
	}
}

// capabilityRequest performs a capability call and mimics the core's single
// init + retry when a plugin returns 428 after reporting uninitialized.
func (c *checker) capabilityRequest(ctx context.Context, method, path string, query url.Values, payload []byte, contentType string, headers map[string]string, timeout time.Duration, probe bool) (*httpResponse, error) {
	build := c.buildRequest(method, path, query, payload, contentType, headers, true)
	run := c.do
	if probe {
		run = c.doProbe
	}
	res, err := run(ctx, timeout, build)
	if err != nil || res.Status != http.StatusPreconditionRequired || !c.initReady {
		return res, err
	}
	if ierr := c.callInit(ctx, c.effectiveConfig); ierr != nil {
		return res, err
	}
	if !c.autoReinitWarn {
		c.autoReinitWarn = true
		c.warn("init_retry", "能力请求返回 428，工具已自动 init 并重试一次（插件在显式 init 后不应丢失配置）", "")
	}
	return run(ctx, timeout, build)
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func formatMap(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, ",")
}

func sortStrings(v []string) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
