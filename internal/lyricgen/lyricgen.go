// Package lyricgen generates synchronized lyrics from song audio using an
// administrator-configured OpenAI-compatible multimodal model.
package lyricgen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

const (
	keyEnabled  = "lyric.gen.enabled"
	keyBaseURL  = "lyric.gen.baseurl"
	keyModel    = "lyric.gen.model"
	keyAPIKey   = "lyric.gen.apikey"
	keyPrompt   = "lyric.gen.prompt"
	keyProtocol = "lyric.gen.protocol"

	// ProtocolChat is the OpenAI-compatible Chat Completions API.
	ProtocolChat = "chat"
	// ProtocolResponses is the OpenAI Responses API (required for GPT-6.3 audio).
	ProtocolResponses = "responses"

	maxErrorBytes = 512

	// PreprocessSourceDirect marks generations that encoded the source audio
	// directly to mono AAC/MP3.
	PreprocessSourceDirect = "source_direct"

	defaultTargetBitrateKbps = 128
)

// DefaultPrompt is the built-in instruction for the audio recognition model.
const DefaultPrompt = `你是高精度逐字歌词识别与时间轴对齐模型。请仔细聆听音频中的人声，只输出可直接使用的增强 LRC 歌词。

格式规则：
1. 每行先写整句开始时间 [mm:ss.xx]；需要区分演唱者时，紧接着写演唱者标签 [Name]（英文半角方括号），再写带逐字/逐词时间标签的歌词文本。
2. 每个歌词单元前必须写 <mm:ss.xx> 时间标签，表示该字/词开始发声的时刻：
   - 中文、日文、韩文按单字标注；
   - 英文和其他拉丁语按单词标注，单词间的正常空格附在对应词文本中；歌词文本中不得出现任何标点符号。
3. 示例：
[00:01.20]<00:01.20>你<00:01.35>好<00:01.55>世<00:01.72>界
[00:02.10]<00:02.10>Hello <00:02.25>world
多人演唱示例：
[00:01.20][Singer A]<00:01.20>你<00:01.35>好<00:01.55>世<00:01.72>界
[00:03.10][Singer B]<00:03.10>Hello <00:03.25>world
4. 句尾拖音或间奏前的最后一句，可以在最后一个字后再写一个不带文字的结束标签，表示该句人声结束；例如：
[00:04.00]<00:04.00>你<00:04.20>好<00:06.50>
5. 按完整歌词句或自然乐句分行，遵循传统歌词的换行方式，不要逐短语、逐字或遇每个换气停顿就换行：
   - 语义上完整的一句占一行，不要把一句话拆成多个 3–6 字的碎片行；
   - 参考歌词中同一行的短语应保留在同一行，不要把并列短语拆开；
   - 只在语义句结束、明显乐句结束或长间奏处换行，不要因为句内气口或短暂停顿另起一行；
   - 连续重复的语气词或拖音（例如连续的“啊”）应合并到相邻乐句或同一行，不要每个音单独成行。
6. 间奏、前奏、尾奏等纯乐器段落不要输出歌词行；无词哼唱、纯气声、无意义的连续语气词（如前奏单独的“啊啊啊”）不是歌词，不要单独输出为歌词行。如果某句人声结束后还有较长拖音或间奏，用结束标签标出实际结束时间。
7. 时间标签必须贴合实际发声起唱时间，并沿时间轴递增；不得按固定间隔平均分配。
8. 只输出带时间标签的原始语言歌词，不要翻译、不要音译、不要改写成其他语言。
9. 不要输出任何解释、标题、Markdown 代码块、注释或其他非歌词内容。
10. 歌词文本必须忠实于音频，不要编造、补全或猜测听不清的内容。
11. 如果没有可靠的人声（纯音乐、伴奏或无法辨认），只输出空内容，不要输出任何文字。
12. 如果用户提供了原歌词，只能将其作为辨认文字内容和分行的参考；原歌词的时间轴和与音频的对应关系可能不准确，个别断句可能有误，必须以实际音频为准重新识别歌词、确定时间轴；但除明显错误外应沿用原歌词的整行分行，不要自行拆成短行。
13. 只有歌曲有多位演唱者或明显不同的人声声部时，才需要区分演唱者：
   - 每行在整句时间标签之后、第一个逐字时间标签之前加演唱者标签，使用英文半角方括号，格式如 [00:01.20][Singer A]<00:01.20>你<00:01.35>好。
   - 歌曲信息给出了多个艺人名称时，优先使用这些名称作为标签（如 [张三]）；无法可靠判断某个名称对应哪个声部时，改用 [Singer A]、[Singer B] 等英文占位符，不得猜测或编造人名。
   - 只给出一个艺人名称但音频中确实有另一个明显不同的演唱者时，该艺人的声部使用其名称，其他声部使用占位符；无法判断归属时全部使用占位符。
   - 艺人字段为空、未知或只是占位写法（如 Unknown Artist、未知艺术家）时，视为没有艺人名称；若音频有多位演唱者，使用 [Singer A]、[Singer B] 等占位符区分不同演唱者。
   - 同一演唱者在全曲中保持同一标签；多人齐唱或合唱同一句时使用 [Chorus]，伴唱或和声可使用 [Harmony]。
   - 如果整首歌只有一位演唱者或单一声部（包括只有一位艺人、音频中没有其他独立演唱者的情况），所有行都必须省略演唱者标签，不要给任何行加上 [艺人名]、[Singer A] 等标签。
14. 歌词文本中完全不要出现任何标点符号（包括逗号、句号、问号、感叹号、顿号、分号、冒号、引号、括号、破折号、省略号、斜杠等），也不要保留或补加标点：
   - 乐句内的气口、换气或短语停顿一律用空格分隔，不要使用逗号或其他标点；
   - 英文及拉丁字母歌词保留单词之间的正常空格，气口和停顿同样用空格分隔；
   - 中文、日文、韩文等歌词的气口和短语停顿全部用空格分隔；
   - 参考歌词中的标点必须去掉，只保留歌词文字，并按原意用空格分隔气口和停顿；
   - 只能用空格分隔气口和停顿，不得改写、增删原有歌词文字，也不要把空格写进时间标签里。`

const defaultPrompt = DefaultPrompt

const referenceInstruction = `用户可能提供原歌词作为参考。原歌词的时间轴、与音频的匹配和个别断句可能有误，不能照搬时间轴；但原歌词的分行结构应作为分行和断句的主要参考：除明显错误外，请沿用原歌词的整句分行，不要自行把一个完整句子拆成多个短行，也不要把同一行的并列短语拆开。文字内容以实际音频为准重新核对，逐字时间以实际音频为准对齐。原歌词中的标点一律去除，只保留歌词文字；原歌词用标点或空格分隔短语和停顿的地方，请按上述规则统一改为用空格分隔气口。原歌词中的演唱者/声部标记仅供参考，请按上述规则重新确定并统一格式。`

func formatDurationText(seconds float64) string {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return ""
	}
	total := int(math.Round(seconds))
	if total < 1 {
		total = 1
	}
	h := total / 3600
	m := (total / 60) % 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func buildUserText(title, artist string, durationSeconds float64, reference string) string {
	parts := make([]string, 0, 3)
	if t := strings.TrimSpace(title); t != "" {
		parts = append(parts, "歌名："+t)
	}
	if a := strings.TrimSpace(artist); a != "" {
		parts = append(parts, "艺人："+a)
	}
	if duration := formatDurationText(durationSeconds); duration != "" {
		parts = append(parts, "时长："+duration)
	}
	text := strings.Join(parts, " ")
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return text
	}
	return text + "\n\n原歌词（仅供参考，时间轴、与音频的匹配和断句都可能不准确）：\n" + reference
}

func buildSystemPrompt(prompt, reference string) string {
	if strings.TrimSpace(reference) == "" {
		return prompt
	}
	return strings.TrimSpace(prompt) + "\n\n" + referenceInstruction
}

// Settings is the full runtime configuration, including the decrypted key.
type Settings struct {
	Enabled  bool
	BaseURL  string
	Model    string
	APIKey   string
	Prompt   string
	Protocol string
}

// Usage is the token usage accumulated for the audio-recognition model.
type Usage struct {
	Requests         int64 `json:"requests"`
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	TotalTokens      int64 `json:"totalTokens"`
	TodayRequests    int64 `json:"todayRequests"`
	TodayTokens      int64 `json:"todayTokens"`
}

// Public is the browser-facing shape: it never includes the API key.
type Public struct {
	Enabled  bool   `json:"enabled"`
	BaseURL  string `json:"baseUrl"`
	Model    string `json:"model"`
	Protocol string `json:"protocol"`
	HasKey   bool   `json:"hasKey"`
	Prompt   string `json:"prompt"`
	Usage    Usage  `json:"usage"`
}

// audioInfo holds the source audio properties we need for preprocessing.
type audioInfo struct {
	CodecName  string
	SampleRate int
	Channels   int
	BitRate    int     // audio stream bit rate in bits/s, 0 when unknown
	Duration   float64 // seconds
}

// Service manages lyric generation settings and model calls.
type Service struct {
	settingsMu sync.RWMutex
	store      *store.Store
	key        []byte
	log        *slog.Logger
	client     *http.Client
	lookPath   func(string) (string, error)

	// Injectable command hooks; New points them at the real ffprobe/ffmpeg
	// implementations. Tests replace them to run without external binaries.
	probeAudio func(ctx context.Context, audioPath string) (audioInfo, error)
	ffmpegRun  func(ctx context.Context, args []string) (string, error)
}

// New creates a lyric generation service backed by the application store.
func New(st *store.Store, key []byte, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	svc := &Service{
		store:    st,
		key:      key,
		log:      log,
		client:   &http.Client{},
		lookPath: exec.LookPath,
	}
	svc.probeAudio = svc.ffprobeAudio
	svc.ffmpegRun = svc.defaultFFmpeg
	return svc
}

func (s *Service) setting(ctx context.Context, key string) (string, error) {
	v, _, err := s.store.Setting(ctx, key)
	if err != nil {
		return "", fmt.Errorf("读取歌词生成配置失败: %w", err)
	}
	return v, nil
}

// Settings reads the decrypted configuration from the store.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()

	raw := make(map[string]string, 6)
	for _, k := range []string{keyEnabled, keyBaseURL, keyModel, keyAPIKey, keyPrompt, keyProtocol} {
		v, err := s.setting(ctx, k)
		if err != nil {
			return Settings{}, err
		}
		raw[k] = v
	}
	out := Settings{
		Enabled:  raw[keyEnabled] == "1",
		BaseURL:  strings.TrimRight(strings.TrimSpace(raw[keyBaseURL]), "/"),
		Model:    strings.TrimSpace(raw[keyModel]),
		Prompt:   strings.TrimSpace(raw[keyPrompt]),
		Protocol: strings.ToLower(strings.TrimSpace(raw[keyProtocol])),
	}
	if out.Protocol != ProtocolResponses {
		out.Protocol = ProtocolChat
	}
	if out.Prompt == "" {
		out.Prompt = DefaultPrompt
	}
	if enc := strings.TrimSpace(raw[keyAPIKey]); enc != "" {
		if blob, err := base64.StdEncoding.DecodeString(enc); err == nil {
			if plain, err := auth.Decrypt(s.key, blob); err == nil {
				out.APIKey = plain
			} else {
				s.log.Debug("decrypt lyric generation api key failed")
			}
		}
	}
	return out, nil
}

// PublicSettings returns the configuration without the API key.
func (s *Service) PublicSettings(ctx context.Context) (Public, error) {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return Public{}, err
	}
	pub := Public{
		Enabled:  cfg.Enabled,
		BaseURL:  cfg.BaseURL,
		Model:    cfg.Model,
		Protocol: cfg.Protocol,
		HasKey:   cfg.APIKey != "",
		Prompt:   cfg.Prompt,
	}
	if total, today, err := s.store.LyricGenerationUsage(ctx, time.Now().Format("2006-01-02")); err == nil {
		pub.Usage = Usage{
			Requests:         total.Requests,
			PromptTokens:     total.PromptTokens,
			CompletionTokens: total.CompletionTokens,
			TotalTokens:      total.TotalTokens,
			TodayRequests:    today.Requests,
			TodayTokens:      today.TotalTokens,
		}
	} else {
		s.log.Debug("read lyric generation usage", "err", err)
	}
	return pub, nil
}

// Save validates and persists all settings together using the Chat Completions
// protocol. A blank API key is kept only when the endpoint is unchanged;
// clearKey or a new endpoint clears it.
func (s *Service) Save(ctx context.Context, enabled bool, baseURL, model, apiKey, prompt string, clearKey bool) error {
	return s.SaveWithProtocol(ctx, enabled, baseURL, model, apiKey, prompt, clearKey, ProtocolChat)
}

// SaveWithProtocol is Save with an explicit API protocol ("chat" or
// "responses").
func (s *Service) SaveWithProtocol(ctx context.Context, enabled bool, baseURL, model, apiKey, prompt string, clearKey bool, protocol string) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		protocol = ProtocolChat
	}
	if protocol != ProtocolChat && protocol != ProtocolResponses {
		return errors.New("协议类型只能为 chat 或 responses")
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return errors.New("请填写接口地址")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return errors.New("接口地址必须是有效的 http:// 或 https:// 地址")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return errors.New("请填写模型名称")
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		prompt = DefaultPrompt
	}

	previousRaw, _, err := s.store.Setting(ctx, keyBaseURL)
	if err != nil {
		return fmt.Errorf("读取歌词生成配置失败: %w", err)
	}
	previous := strings.TrimRight(strings.TrimSpace(previousRaw), "/")

	values := map[string]string{
		keyEnabled:  boolStr(enabled),
		keyBaseURL:  baseURL,
		keyModel:    model,
		keyPrompt:   prompt,
		keyProtocol: protocol,
	}
	apiKey = strings.TrimSpace(apiKey)
	switch {
	case clearKey || (apiKey == "" && baseURL != previous):
		values[keyAPIKey] = ""
	case apiKey != "":
		enc, err := auth.Encrypt(s.key, apiKey)
		if err != nil {
			return fmt.Errorf("加密 API Key 失败: %w", err)
		}
		values[keyAPIKey] = base64.StdEncoding.EncodeToString(enc)
	}
	if err := s.store.SetSettings(ctx, values); err != nil {
		return fmt.Errorf("保存歌词生成配置失败: %w", err)
	}
	return nil
}

// Enabled reports whether the model is switched on and fully configured.
func (s *Service) Enabled(ctx context.Context) bool {
	cfg, err := s.Settings(ctx)
	return err == nil && cfg.Enabled && cfg.BaseURL != "" && cfg.Model != "" && cfg.APIKey != ""
}

// Model returns the configured model name, or an empty string on failure.
func (s *Service) Model(ctx context.Context) string {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return ""
	}
	return cfg.Model
}

// GenerateWithClient runs one generation using the provided HTTP client.
func (s *Service) GenerateWithClient(ctx context.Context, client *http.Client, audioPath, title, artist string) (string, error) {
	lyrics, _, _, err := s.generate(ctx, client, audioPath, title, artist, "", nil, nil)
	return lyrics, err
}

// GenerateWithClientReference runs one generation using the provided HTTP
// client and existing lyric text as a reference.
func (s *Service) GenerateWithClientReference(ctx context.Context, client *http.Client, audioPath, title, artist, reference string) (string, error) {
	lyrics, _, _, err := s.generate(ctx, client, audioPath, title, artist, reference, nil, nil)
	return lyrics, err
}

// ListModels reads the OpenAI-compatible /models list for the form values,
// falling back to the stored audio-model key for the same endpoint.
func (s *Service) ListModels(ctx context.Context, baseURL, apiKey string, clearKey bool) ([]string, error) {
	stored, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = stored.BaseURL
	}
	if strings.TrimSpace(apiKey) == "" && !clearKey && baseURL == stored.BaseURL {
		apiKey = stored.APIKey
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("请填写有效的 HTTP 或 HTTPS 接口地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.JoinPath("models").String(), nil)
	if err != nil {
		return nil, errors.New("接口地址无效")
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接模型接口，请检查地址或网络")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, errors.New("接口拒绝访问，请检查 API Key 和模型权限")
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("无法获取模型列表（HTTP %d）", res.StatusCode)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&body); err != nil {
		return nil, errors.New("接口未返回兼容的模型列表")
	}
	ids := make([]string, 0, len(body.Data))
	seen := map[string]bool{}
	for _, item := range body.Data {
		id := strings.TrimSpace(item.ID)
		if id != "" && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// Generate recognizes lyrics from the audio file at audioPath.
func (s *Service) Generate(ctx context.Context, audioPath, title, artist string) (string, error) {
	lyrics, _, _, err := s.GenerateWithInfo(ctx, audioPath, title, artist)
	return lyrics, err
}

// GenerateWithReference recognizes lyrics using existing lyric text as a
// reference.
func (s *Service) GenerateWithReference(ctx context.Context, audioPath, title, artist, reference string) (string, error) {
	lyrics, _, _, err := s.GenerateWithInfoReference(ctx, audioPath, title, artist, reference)
	return lyrics, err
}

// GenerateWithInfo recognizes lyrics and also reports the preprocessing path
// and any fallback reason. preprocess/fallbackReason are populated before the
// model request so callers can persist them even when generation fails later.
func (s *Service) GenerateWithInfo(ctx context.Context, audioPath, title, artist string) (lyrics, preprocess, fallbackReason string, err error) {
	return s.GenerateWithInfoReference(ctx, audioPath, title, artist, "")
}

// GenerateWithInfoReference is GenerateWithInfo with existing lyric text as a
// reference.
func (s *Service) GenerateWithInfoReference(ctx context.Context, audioPath, title, artist, reference string) (lyrics, preprocess, fallbackReason string, err error) {
	lyrics, preprocess, fallbackReason, _, err = s.GenerateWithInfoProgressReference(ctx, audioPath, title, artist, reference, nil)
	return lyrics, preprocess, fallbackReason, err
}

// GenerateWithInfoProgress is GenerateWithInfo with optional stage progress
// callbacks and per-stage timing/token metrics for the admin task view.
func (s *Service) GenerateWithInfoProgress(ctx context.Context, audioPath, title, artist string,
	progress func(stage, detail string)) (lyrics, preprocess, fallbackReason string, metrics store.LyricGenerationMetrics, err error) {
	return s.GenerateWithInfoProgressReference(ctx, audioPath, title, artist, "", progress)
}

// GenerateWithInfoProgressReference is GenerateWithInfoProgress with existing
// lyric text as a reference.
func (s *Service) GenerateWithInfoProgressReference(ctx context.Context, audioPath, title, artist, reference string,
	progress func(stage, detail string)) (lyrics, preprocess, fallbackReason string, metrics store.LyricGenerationMetrics, err error) {
	lyrics, preprocess, fallbackReason, err = s.generate(ctx, s.client, audioPath, title, artist, reference, progress, &metrics)
	return lyrics, preprocess, fallbackReason, metrics, err
}

func (s *Service) generate(ctx context.Context, client *http.Client, audioPath, title, artist, reference string,
	progress func(stage, detail string), metrics *store.LyricGenerationMetrics) (lyrics, preprocess, fallbackReason string, err error) {
	if metrics == nil {
		metrics = &store.LyricGenerationMetrics{}
	}
	addStage := func(stage string, start time.Time) {
		if metrics.StageDurationsMs == nil {
			metrics.StageDurationsMs = map[string]int64{}
		}
		ms := time.Since(start).Milliseconds()
		if ms < 0 {
			ms = 0
		}
		metrics.StageDurationsMs[stage] += ms
	}
	emit := func(stage, detail string) {
		if progress != nil {
			progress(stage, detail)
		}
	}
	cfg, err := s.Settings(ctx)
	if err != nil {
		return "", "", "", err
	}
	start := time.Now()
	defer func() {
		duration := time.Since(start).Round(time.Millisecond).String()
		attrs := []any{"model", cfg.Model, "duration", duration}
		if preprocess != "" {
			attrs = append(attrs, "preprocess", preprocess)
		}
		if fallbackReason != "" {
			attrs = append(attrs, "fallbackReason", fallbackReason)
		}
		if len(metrics.StageDurationsMs) > 0 {
			attrs = append(attrs, "stagesMs", metrics.StageDurationsMs)
		}
		if metrics.PromptTokens > 0 || metrics.CompletionTokens > 0 || metrics.TotalTokens > 0 {
			attrs = append(attrs, "promptTokens", metrics.PromptTokens,
				"completionTokens", metrics.CompletionTokens, "totalTokens", metrics.TotalTokens)
		}
		if err != nil {
			attrs = append(attrs, "err", errorSummary(err, cfg.APIKey))
			s.log.Warn("lyric generation failed", attrs...)
		} else {
			s.log.Info("lyric generation completed", attrs...)
		}
	}()

	if cfg.BaseURL == "" || cfg.Model == "" {
		return "", "", "", errors.New("请先配置多模态模型地址和模型名称")
	}
	if !cfg.Enabled {
		return "", "", "", errors.New("多模态歌词生成未启用")
	}
	if cfg.APIKey == "" {
		return "", "", "", errors.New("请先配置模型 API Key")
	}
	if client == nil {
		client = s.client
	}
	if client == nil {
		client = http.DefaultClient
	}

	if strings.TrimSpace(audioPath) == "" {
		return "", "", "", errors.New("音频文件路径为空")
	}
	stat, err := os.Stat(audioPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", "", errors.New("音频文件不存在")
		}
		return "", "", "", fmt.Errorf("读取音频文件失败: %s", errorSummary(err, ""))
	}
	if stat.IsDir() {
		return "", "", "", errors.New("音频路径不是文件")
	}

	emit("probing", "读取音频信息")
	stageStart := time.Now()
	srcInfo, err := s.probe(ctx, audioPath)
	addStage("probing", stageStart)
	if err != nil {
		return "", "", "", err
	}
	bitrateKbps := targetAACBitrate(srcInfo)
	emit("probing", fmt.Sprintf("%s %dHz %d声道", srcInfo.CodecName, srcInfo.SampleRate, srcInfo.Channels))

	workDir, err := os.MkdirTemp("", "lyricgen-*")
	if err != nil {
		return "", "", "", fmt.Errorf("创建临时目录失败: %s", errorSummary(err, ""))
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	preprocess = PreprocessSourceDirect
	fallbackReason = ""
	emit("encoding", fmt.Sprintf("源文件 AAC %dkbps", bitrateKbps))
	m4aPath := filepath.Join(workDir, "audio.m4a")
	stageStart = time.Now()
	if err := s.encodeMonoAAC(ctx, audioPath, m4aPath, bitrateKbps); err != nil {
		addStage("encoding", stageStart)
		return "", preprocess, fallbackReason, err
	}
	addStage("encoding", stageStart)
	data, err := readEncodedAudio(m4aPath)
	if err != nil {
		return "", preprocess, fallbackReason, err
	}

	emit("model", cfg.Model)
	stageStart = time.Now()
	lyrics, status, usage, err := s.postModel(ctx, client, cfg, title, artist, srcInfo.Duration, reference, data, "m4a")
	addStage("model", stageStart)
	addUsage(metrics, usage)
	if err != nil && shouldRetryWithMP3(status) {
		s.log.Warn("model rejected m4a audio, retrying with mp3", "model", cfg.Model, "status", status, "preprocess", preprocess)
		emit("encoding", "模型拒绝 m4a，转 MP3 重试")
		mp3Path := filepath.Join(workDir, "audio.mp3")
		stageStart = time.Now()
		encErr := s.encodeMonoMP3(ctx, audioPath, mp3Path, bitrateKbps)
		addStage("encoding", stageStart)
		if encErr != nil {
			return "", preprocess, fallbackReason, encErr
		}
		mp3Data, readErr := readEncodedAudio(mp3Path)
		if readErr != nil {
			return "", preprocess, fallbackReason, readErr
		}
		emit("model", cfg.Model)
		stageStart = time.Now()
		lyrics, _, usage, err = s.postModel(ctx, client, cfg, title, artist, srcInfo.Duration, reference, mp3Data, "mp3")
		addStage("model", stageStart)
		addUsage(metrics, usage)
	}
	if err != nil {
		return "", preprocess, fallbackReason, err
	}
	return lyrics, preprocess, fallbackReason, nil
}

type modelUsage struct {
	prompt     int64
	completion int64
	total      int64
}

func addUsage(metrics *store.LyricGenerationMetrics, usage modelUsage) {
	if metrics == nil {
		return
	}
	metrics.PromptTokens += usage.prompt
	metrics.CompletionTokens += usage.completion
	metrics.TotalTokens += usage.total
}

func shouldRetryWithMP3(status int) bool {
	switch status {
	case http.StatusBadRequest, http.StatusNotAcceptable, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

func (s *Service) postModel(ctx context.Context, client *http.Client, cfg Settings, title, artist string, durationSeconds float64, reference string, data []byte, format string) (string, int, modelUsage, error) {
	if cfg.Protocol == ProtocolResponses {
		return s.postResponsesModel(ctx, client, cfg, title, artist, durationSeconds, reference, data, format)
	}
	payload := map[string]any{
		"model": cfg.Model,
		"messages": []any{
			map[string]any{"role": "system", "content": buildSystemPrompt(cfg.Prompt, reference)},
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": buildUserText(title, artist, durationSeconds, reference)},
					map[string]any{
						"type": "input_audio",
						"input_audio": map[string]any{
							"data":   base64.StdEncoding.EncodeToString(data),
							"format": format,
						},
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", 0, modelUsage{}, fmt.Errorf("构造模型请求失败: %w", err)
	}

	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", 0, modelUsage{}, errors.New("构造模型请求失败")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", 0, modelUsage{}, errors.New("模型请求超时")
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return "", 0, modelUsage{}, errors.New("模型请求已取消")
		}
		return "", 0, modelUsage{}, fmt.Errorf("请求模型失败: %s", errorSummary(unwrapURLError(err), cfg.APIKey))
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	status := resp.StatusCode
	if status < 200 || status >= 300 {
		msg := fmt.Sprintf("模型 HTTP %d", status)
		if snippet := strings.TrimSpace(string(raw)); snippet != "" {
			msg += ": " + snippet
		}
		return "", status, modelUsage{}, errors.New(truncateBytes(redactSensitive(msg, cfg.APIKey), maxErrorBytes))
	}
	if readErr != nil {
		return "", status, modelUsage{}, fmt.Errorf("读取模型响应失败: %s", errorSummary(readErr, cfg.APIKey))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content messageContent `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", status, modelUsage{}, errors.New("模型响应格式无法解析")
	}
	usage := modelUsage{
		prompt:     parsed.Usage.PromptTokens,
		completion: parsed.Usage.CompletionTokens,
		total:      parsed.Usage.TotalTokens,
	}
	if usage.total <= 0 {
		usage.total = usage.prompt + usage.completion
	}
	s.recordUsage(ctx, parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, parsed.Usage.TotalTokens)
	if len(parsed.Choices) == 0 {
		return "", status, usage, errors.New("模型未返回歌词内容")
	}
	content := stripFences(string(parsed.Choices[0].Message.Content))
	if content == "" {
		return "", status, usage, errors.New("模型未返回歌词内容")
	}
	return content, status, usage, nil
}

func responseAudioMIME(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "m4a":
		return "audio/mp4"
	case "wav":
		return "audio/wav"
	default:
		return "audio/mpeg"
	}
}

// postResponsesModel calls the OpenAI Responses API for models such as
// gpt-6.3-astra that accept audio understanding there instead of Chat
// Completions.
func (s *Service) postResponsesModel(ctx context.Context, client *http.Client, cfg Settings, title, artist string, durationSeconds float64, reference string, data []byte, format string) (string, int, modelUsage, error) {
	audioURL := "data:" + responseAudioMIME(format) + ";base64," + base64.StdEncoding.EncodeToString(data)
	payload := map[string]any{
		"model":        cfg.Model,
		"instructions": buildSystemPrompt(cfg.Prompt, reference),
		"input": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "input_text", "text": buildUserText(title, artist, durationSeconds, reference)},
					map[string]any{"type": "input_audio", "audio_url": audioURL},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", 0, modelUsage{}, fmt.Errorf("构造模型请求失败: %w", err)
	}
	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/responses"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", 0, modelUsage{}, errors.New("构造模型请求失败")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", 0, modelUsage{}, errors.New("模型请求超时")
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return "", 0, modelUsage{}, errors.New("模型请求已取消")
		}
		return "", 0, modelUsage{}, fmt.Errorf("请求模型失败: %s", errorSummary(unwrapURLError(err), cfg.APIKey))
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	status := resp.StatusCode
	if status < 200 || status >= 300 {
		msg := fmt.Sprintf("模型 HTTP %d", status)
		if snippet := strings.TrimSpace(string(raw)); snippet != "" {
			msg += ": " + snippet
		}
		return "", status, modelUsage{}, errors.New(truncateBytes(redactSensitive(msg, cfg.APIKey), maxErrorBytes))
	}
	if readErr != nil {
		return "", status, modelUsage{}, fmt.Errorf("读取模型响应失败: %s", errorSummary(readErr, cfg.APIKey))
	}

	var parsed struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", status, modelUsage{}, errors.New("模型响应格式无法解析")
	}
	usage := modelUsage{
		prompt:     parsed.Usage.InputTokens,
		completion: parsed.Usage.OutputTokens,
		total:      parsed.Usage.TotalTokens,
	}
	if usage.total <= 0 {
		usage.total = usage.prompt + usage.completion
	}
	s.recordUsage(ctx, parsed.Usage.InputTokens, parsed.Usage.OutputTokens, parsed.Usage.TotalTokens)
	var b strings.Builder
	for _, item := range parsed.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" || part.Type == "text" {
				b.WriteString(part.Text)
			}
		}
	}
	content := stripFences(b.String())
	if content == "" {
		content = stripFences(parsed.OutputText)
	}
	if content == "" {
		return "", status, usage, errors.New("模型未返回歌词内容")
	}
	return content, status, usage, nil
}

func (s *Service) recordUsage(ctx context.Context, prompt, completion, total int64) {
	if total <= 0 {
		total = prompt + completion
	}
	if err := s.store.AddLyricGenerationUsage(ctx, time.Now().Format("2006-01-02"), prompt, completion, total); err != nil {
		s.log.Debug("record lyric generation usage", "err", err)
	}
}

// messageContent accepts either a plain string or an array of content parts.
type messageContent string

func (c *messageContent) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*c = ""
		return nil
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*c = messageContent(s)
		return nil
	case '[':
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(trimmed, &parts); err != nil {
			return err
		}
		var b strings.Builder
		for _, part := range parts {
			if part.Type == "" || part.Type == "text" {
				b.WriteString(part.Text)
			}
		}
		*c = messageContent(b.String())
		return nil
	default:
		return errors.New("unsupported message content")
	}
}

func (s *Service) resolveBinary(name string) (string, error) {
	lookPath := s.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	bin, err := lookPath(name)
	if err != nil || strings.TrimSpace(bin) == "" {
		if err == nil {
			err = errors.New("not found")
		}
		return "", err
	}
	return bin, nil
}

func (s *Service) probe(ctx context.Context, audioPath string) (audioInfo, error) {
	if s.probeAudio != nil {
		return s.probeAudio(ctx, audioPath)
	}
	return s.ffprobeAudio(ctx, audioPath)
}

func (s *Service) runFFmpeg(ctx context.Context, args []string) (string, error) {
	if s.ffmpegRun != nil {
		return s.ffmpegRun(ctx, args)
	}
	return s.defaultFFmpeg(ctx, args)
}

func (s *Service) ffprobeAudio(ctx context.Context, audioPath string) (audioInfo, error) {
	bin, err := s.resolveBinary("ffprobe")
	if err != nil {
		return audioInfo{}, errors.New("未找到 ffprobe，无法读取音频信息")
	}
	cmd := exec.CommandContext(ctx, bin,
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name,sample_rate,channels,bit_rate,duration:format=duration",
		"-of", "json",
		audioPath,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return audioInfo{}, errors.New("读取音频信息超时或已取消")
		}
		detail := textutil.FirstLine(stderr.String())
		if detail == "" {
			detail = errorSummary(err, "")
		}
		return audioInfo{}, fmt.Errorf("读取音频信息失败: %s", truncateBytes(redactSensitive(detail, ""), maxErrorBytes))
	}
	return parseFFProbeOutput(stdout.Bytes())
}

func (s *Service) defaultFFmpeg(ctx context.Context, args []string) (string, error) {
	bin, err := s.resolveBinary("ffmpeg")
	if err != nil {
		return "", errors.New("未找到 ffmpeg")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	err = cmd.Run()
	return stderr.String(), err
}

type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	t := strings.TrimSpace(string(b))
	if t == "" || t == "null" {
		*f = ""
		return nil
	}
	if t[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(t)
	return nil
}

func parseFFProbeOutput(data []byte) (audioInfo, error) {
	var raw struct {
		Streams []struct {
			CodecName  flexString `json:"codec_name"`
			SampleRate flexString `json:"sample_rate"`
			Channels   flexString `json:"channels"`
			BitRate    flexString `json:"bit_rate"`
			Duration   flexString `json:"duration"`
		} `json:"streams"`
		Format struct {
			Duration flexString `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return audioInfo{}, errors.New("音频信息格式无法解析")
	}
	if len(raw.Streams) == 0 {
		return audioInfo{}, errors.New("音频文件不包含音频流")
	}
	st := raw.Streams[0]
	info := audioInfo{
		CodecName:  strings.ToLower(strings.TrimSpace(string(st.CodecName))),
		SampleRate: parseFlexInt(st.SampleRate),
		Channels:   parseFlexInt(st.Channels),
		BitRate:    parseFlexInt(st.BitRate),
		Duration:   parseFlexFloat(st.Duration),
	}
	if info.Duration <= 0 {
		info.Duration = parseFlexFloat(raw.Format.Duration)
	}
	if info.BitRate < 0 {
		info.BitRate = 0
	}
	return info, nil
}

func parseFlexInt(v flexString) int {
	n, err := strconv.Atoi(strings.TrimSpace(string(v)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func parseFlexFloat(v flexString) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(string(v)), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

// isLosslessCodec reports whether an ffprobe codec name is lossless.
func isLosslessCodec(codec string) bool {
	c := strings.ToLower(strings.TrimSpace(codec))
	if strings.HasPrefix(c, "pcm_") {
		return true
	}
	switch c {
	case "flac", "alac", "wavpack", "ape", "tta", "tak", "mlp", "truehd":
		return true
	}
	return false
}

// targetAACBitrate picks the mono AAC bitrate: lossless sources use 128k;
// lossy sources at or below 128k keep their floor whole-kbps rate without
// upscaling; lossy sources above 128k or with unknown bitrate use 128k.
func targetAACBitrate(info audioInfo) int {
	if isLosslessCodec(info.CodecName) {
		return defaultTargetBitrateKbps
	}
	if info.BitRate > 0 && info.BitRate <= defaultTargetBitrateKbps*1000 {
		kbps := info.BitRate / 1000
		if kbps < 1 {
			kbps = 1
		}
		if kbps > defaultTargetBitrateKbps {
			kbps = defaultTargetBitrateKbps
		}
		return kbps
	}
	return defaultTargetBitrateKbps
}

func (s *Service) encodeMonoAAC(ctx context.Context, inputPath, outPath string, kbps int) error {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", inputPath,
		"-vn", "-ac", "1", "-c:a", "aac", "-b:a", fmt.Sprintf("%dk", kbps),
		"-movflags", "+faststart",
		outPath,
	}
	return s.execFFmpegChecked(ctx, args, "音频转码")
}

func (s *Service) encodeMonoMP3(ctx context.Context, inputPath, outPath string, kbps int) error {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", inputPath,
		"-vn", "-ac", "1", "-c:a", "libmp3lame", "-b:a", fmt.Sprintf("%dk", kbps),
		outPath,
	}
	return s.execFFmpegChecked(ctx, args, "音频转码")
}

func (s *Service) execFFmpegChecked(ctx context.Context, args []string, label string) error {
	stderr, err := s.runFFmpeg(ctx, args)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s超时或已取消", label)
		}
		detail := textutil.FirstLine(stderr)
		if detail == "" {
			detail = errorSummary(err, "")
		}
		detail = truncateBytes(redactSensitive(detail, ""), maxErrorBytes)
		return fmt.Errorf("%s失败: %s", label, detail)
	}
	return nil
}

func readEncodedAudio(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取转码音频失败: %s", errorSummary(err, ""))
	}
	if len(data) == 0 {
		return nil, errors.New("音频转码结果为空")
	}
	return data, nil
}

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

var urlPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// redactSensitive removes the API key and full URLs (which may carry query
// credentials) from text that may be returned or logged.
func redactSensitive(s string, apiKey string) string {
	if apiKey != "" {
		s = strings.ReplaceAll(s, apiKey, "[REDACTED]")
	}
	s = urlPattern.ReplaceAllString(s, "[URL]")
	return s
}

func errorSummary(err error, apiKey string) string {
	if err == nil {
		return ""
	}
	msg := redactSensitive(err.Error(), apiKey)
	msg = strings.Join(strings.Fields(msg), " ")
	return truncateBytes(msg, maxErrorBytes)
}

func truncateBytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	const suffix = "..."
	if max <= len(suffix) {
		return suffix[:max]
	}
	limit := max - len(suffix)
	var b strings.Builder
	for _, r := range s {
		n := utf8.RuneLen(r)
		if n < 0 {
			n = 1
		}
		if b.Len()+n > limit {
			break
		}
		b.WriteRune(r)
	}
	return b.String() + suffix
}

func stripFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
		}
		s = strings.TrimSpace(s)
		if strings.HasSuffix(s, "```") {
			s = strings.TrimSuffix(s, "```")
		}
	}
	return strings.TrimSpace(s)
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
