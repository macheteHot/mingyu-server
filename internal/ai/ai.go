// Package ai normalizes messy source metadata with an OpenAI-compatible model.
package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	keyEnabled = "ai.enabled"
	keyBaseURL = "ai.baseurl"
	keyModel   = "ai.model"
	keyAPIKey  = "ai.apikey"
)

type Settings struct {
	Enabled bool
	BaseURL string
	Model   string
	APIKey  string
}

// Usage is the token usage this server recorded from model responses.
type Usage struct {
	Requests         int64 `json:"requests"`
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	TotalTokens      int64 `json:"totalTokens"`
	TodayRequests    int64 `json:"todayRequests"`
	TodayTokens      int64 `json:"todayTokens"`
}

// Balance is the provider account balance, when the endpoint can be queried.
// Strings keep the provider's own precision; Supported is false for APIs that
// do not expose a balance endpoint.
type Balance struct {
	Supported bool   `json:"supported"`
	Available bool   `json:"available"`
	Currency  string `json:"currency,omitempty"`
	Total     string `json:"total,omitempty"`
	Granted   string `json:"granted,omitempty"`
	ToppedUp  string `json:"toppedUp,omitempty"`
	Spent     string `json:"spent,omitempty"`
	Limit     string `json:"limit,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Public is the shape sent to the browser: never includes the key.
type Public struct {
	Enabled bool    `json:"enabled"`
	BaseURL string  `json:"baseUrl"`
	Model   string  `json:"model"`
	HasKey  bool    `json:"hasKey"`
	Usage   Usage   `json:"usage"`
	Balance Balance `json:"balance"`
}

// tokenUsage is the OpenAI-compatible usage block of one response.
type tokenUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

type Input struct {
	Title       string   `json:"title"`
	Uploader    string   `json:"uploader,omitempty"`
	Channel     string   `json:"channel,omitempty"`
	Duration    int      `json:"duration,omitempty"`
	UploadDate  string   `json:"upload_date,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Description string   `json:"description,omitempty"`
}

type Result struct {
	Artist     string  `json:"artist"`
	Title      string  `json:"title"`
	Album      string  `json:"album"`
	Year       int     `json:"year"`
	Confidence float64 `json:"confidence"`
}

type Service struct {
	settingsMu sync.RWMutex
	store      *store.Store
	key        []byte
	log        *slog.Logger
	client     *http.Client
}

const modelRequestMaxAttempts = 3

var (
	modelRetryBaseDelay = 2 * time.Second
	modelAttemptTimeout = 90 * time.Second
)

func New(st *store.Store, key []byte, log *slog.Logger) *Service {
	return &Service{
		store:  st,
		key:    key,
		log:    log,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	get := func(k string) string {
		v, _, _ := s.store.Setting(ctx, k)
		return v
	}
	out := Settings{
		Enabled: get(keyEnabled) == "1",
		BaseURL: strings.TrimRight(strings.TrimSpace(get(keyBaseURL)), "/"),
		Model:   strings.TrimSpace(get(keyModel)),
	}
	if enc := get(keyAPIKey); enc != "" {
		if raw, err := base64.StdEncoding.DecodeString(enc); err == nil {
			if plain, err := auth.Decrypt(s.key, raw); err == nil {
				out.APIKey = plain
			}
		}
	}
	return out, nil
}

func (s *Service) PublicSettings(ctx context.Context) (Public, error) {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return Public{}, err
	}
	pub := Public{Enabled: cfg.Enabled, BaseURL: cfg.BaseURL, Model: cfg.Model, HasKey: cfg.APIKey != ""}
	if total, today, err := s.store.AIUsage(ctx, time.Now().Format("2006-01-02")); err == nil {
		pub.Usage = Usage{
			Requests: total.Requests, PromptTokens: total.PromptTokens,
			CompletionTokens: total.CompletionTokens, TotalTokens: total.TotalTokens,
			TodayRequests: today.Requests, TodayTokens: today.TotalTokens,
		}
	} else {
		s.log.Debug("read ai usage", "err", err)
	}
	if cfg.APIKey != "" && cfg.BaseURL != "" {
		bctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		pub.Balance = s.providerBalance(bctx, cfg)
		cancel()
	}
	return pub, nil
}

// Save keeps a blank key only for the same endpoint. Commit all fields
// together so another request cannot see a new address with the previous key.
func (s *Service) Save(ctx context.Context, enabled bool, baseURL, model, apiKey string, clearKey bool) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	previous, _, err := s.store.Setting(ctx, keyBaseURL)
	if err != nil {
		return err
	}
	values := map[string]string{keyEnabled: boolStr(enabled), keyBaseURL: baseURL, keyModel: strings.TrimSpace(model)}
	switch {
	case clearKey || (strings.TrimSpace(apiKey) == "" && baseURL != previous):
		values[keyAPIKey] = ""
	case strings.TrimSpace(apiKey) != "":
		enc, err := auth.Encrypt(s.key, strings.TrimSpace(apiKey))
		if err != nil {
			return err
		}
		values[keyAPIKey] = base64.StdEncoding.EncodeToString(enc)
	}
	return s.store.SetSettings(ctx, values)
}

func (s *Service) Enabled(ctx context.Context) bool {
	cfg, err := s.Settings(ctx)
	return err == nil && cfg.Enabled && cfg.BaseURL != "" && cfg.Model != ""
}

// Clean asks the model to split a messy title into artist and title.
func (s *Service) Clean(ctx context.Context, in Input) (Result, error) {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return Result{}, err
	}
	if !cfg.Enabled {
		return Result{}, errors.New("模型清洗未启用")
	}
	return s.cleanWith(ctx, cfg, in)
}

// ResolveSettings merges form values with stored ones, so the test button works
// before anything is saved.
func (s *Service) ResolveSettings(ctx context.Context, baseURL, model, apiKey string) Settings {
	stored, _ := s.Settings(ctx)
	out := Settings{
		Enabled: true,
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Model:   strings.TrimSpace(model),
		APIKey:  strings.TrimSpace(apiKey),
	}
	if out.BaseURL == "" {
		out.BaseURL = stored.BaseURL
	}
	if out.Model == "" {
		out.Model = stored.Model
	}
	if out.APIKey == "" && out.BaseURL == stored.BaseURL {
		out.APIKey = stored.APIKey
	}
	return out
}

// TestWith performs one real call using the given settings.
func (s *Service) TestWith(ctx context.Context, cfg Settings) (Result, error) {
	return s.cleanWith(ctx, cfg, sampleInput())
}

func sampleInput() Input {
	return Input{
		Title:    "周杰倫 Jay Chou【七里香 Orange Jasmine】-Official Music Video",
		Uploader: "周杰倫 Jay Chou",
		Channel:  "周杰倫 Jay Chou",
		Duration: 304,
	}
}

func (s *Service) cleanWith(ctx context.Context, cfg Settings, in Input) (Result, error) {
	if cfg.BaseURL == "" || cfg.Model == "" {
		return Result{}, errors.New("请先填写接口地址和模型 ID")
	}

	in.Description = truncate(in.Description, 1200)
	userPayload, _ := json.Marshal(in)

	payload := map[string]any{
		"model":       cfg.Model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": string(userPayload)},
		},
		"response_format": map[string]string{"type": "json_object"},
	}

	content, err := s.chat(ctx, cfg, payload)
	if err != nil {
		return Result{}, err
	}

	var res Result
	if err := json.Unmarshal([]byte(stripFences(content)), &res); err != nil {
		return Result{}, fmt.Errorf("模型返回的不是 JSON: %w", err)
	}
	res.Artist = strings.TrimSpace(res.Artist)
	res.Title = strings.TrimSpace(res.Title)
	res.Album = strings.TrimSpace(res.Album)
	if res.Title == "" {
		return Result{}, errors.New("模型返回了空的歌名")
	}
	return res, nil
}

// RankItem is one candidate handed to the ranking prompt.
type RankItem struct {
	Key      string `json:"key"`
	Source   string `json:"source"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Duration int    `json:"duration"`
}

// RankEntry is one row of the model's answer: an ordered key, optionally with a
// cleaned artist and title.
type RankEntry struct {
	Key    string `json:"key"`
	Artist string `json:"artist,omitempty"`
	Title  string `json:"title,omitempty"`
}

// Rank orders the merged candidates. order is the configured source priority.
func (s *Service) Rank(ctx context.Context, query string, order []string, items []RankItem) ([]RankEntry, error) {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, errors.New("模型未启用")
	}
	if len(items) == 0 {
		return nil, nil
	}

	payload, _ := json.Marshal(map[string]any{
		"query":      query,
		"order":      order,
		"candidates": items,
	})
	body := map[string]any{
		"model":       cfg.Model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": rankPrompt},
			{"role": "user", "content": string(payload)},
		},
		"response_format": map[string]string{"type": "json_object"},
	}

	content, err := s.chat(ctx, cfg, body)
	if err != nil {
		return nil, err
	}
	var out struct {
		Order []RankEntry `json:"order"`
	}
	if err := json.Unmarshal([]byte(stripFences(content)), &out); err != nil {
		return nil, fmt.Errorf("模型返回的不是 JSON: %w", err)
	}
	return out.Order, nil
}

// ErrTranslationCount marks an answer whose line count does not match the
// request, so the translations cannot be aligned. Callers retry with a smaller
// chunk instead of discarding the whole lyric.
var ErrTranslationCount = errors.New("译文行数与原文不一致")

// TranslateLyrics asks the model to translate each lyric line into Simplified
// Chinese. The answer is index-aligned with lines; already-Chinese lines and
// noise come back as an empty string. The original text is never rewritten.
func (s *Service) TranslateLyrics(ctx context.Context, lines []string) ([]string, error) {
	return s.TranslateLyricsTo(ctx, lines, "简体中文")
}

// TranslateLyricsTo translates each lyric line into targetName (a human
// readable language name such as "English" or "日本語"). The answer stays
// index-aligned with lines; lines already in the target language and noise
// come back as an empty string.
func (s *Service) TranslateLyricsTo(ctx context.Context, lines []string, targetName string) ([]string, error) {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, errors.New("模型翻译未启用")
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return nil, errors.New("请先填写接口地址和模型 ID")
	}
	if len(lines) == 0 {
		return nil, nil
	}

	payload, _ := json.Marshal(map[string]any{"lines": lines})
	body := map[string]any{
		"model":       cfg.Model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": lyricTranslatePromptFor(targetName)},
			{"role": "user", "content": string(payload)},
		},
		"response_format": map[string]string{"type": "json_object"},
	}

	content, err := s.chat(ctx, cfg, body)
	if err != nil {
		return nil, err
	}
	var out struct {
		Translations []string `json:"translations"`
	}
	if err := json.Unmarshal([]byte(stripFences(content)), &out); err != nil {
		return nil, fmt.Errorf("模型返回的不是 JSON: %w", err)
	}
	if len(out.Translations) != len(lines) {
		return nil, fmt.Errorf("%w: 模型返回了 %d 行译文,应为 %d 行", ErrTranslationCount, len(out.Translations), len(lines))
	}
	for i, line := range out.Translations {
		out.Translations[i] = truncate(strings.Join(strings.Fields(line), " "), 400)
	}
	return out.Translations, nil
}

func (s *Service) chat(ctx context.Context, cfg Settings, payload map[string]any) (string, error) {
	return s.chatWithUsage(ctx, cfg, payload, nil)
}

func (s *Service) chatWithUsage(ctx context.Context, cfg Settings, payload map[string]any, usage *tokenUsage) (string, error) {
	url := cfg.BaseURL + "/chat/completions"

	send := func(attemptCtx context.Context, withFormat bool) (string, int, error) {
		p := payload
		if !withFormat {
			clone := make(map[string]any, len(payload))
			for k, v := range payload {
				if k == "response_format" {
					continue
				}
				clone[k] = v
			}
			p = clone
		}
		data, _ := json.Marshal(p)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, url, bytes.NewReader(data))
		if err != nil {
			return "", 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		if cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return "", 0, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode >= 300 {
			return "", resp.StatusCode, fmt.Errorf("model HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
		}
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
			Usage tokenUsage `json:"usage"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", resp.StatusCode, fmt.Errorf("cannot parse model response: %w", err)
		}
		if len(out.Choices) == 0 {
			return "", resp.StatusCode, errors.New("model returned no choices")
		}
		s.recordUsage(out.Usage)
		if usage != nil {
			*usage = out.Usage
		}
		return out.Choices[0].Message.Content, resp.StatusCode, nil
	}

	var lastErr error
	for attempt := 1; attempt <= modelRequestMaxAttempts; attempt++ {
		attemptCtx, cancel := ctx, context.CancelFunc(func() {})
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > modelAttemptTimeout {
			attemptCtx, cancel = context.WithTimeout(ctx, modelAttemptTimeout)
		}
		content, status, err := send(attemptCtx, true)
		// Some servers reject response_format; retry once without it.
		if err != nil && status == http.StatusBadRequest {
			if s.log != nil {
				s.log.Debug("retrying model without response_format", "err", err)
			}
			content, status, err = send(attemptCtx, false)
		}
		cancel()
		if err == nil {
			return content, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if attempt == modelRequestMaxAttempts || !retryableModelAttempt(status, err) {
			return "", err
		}
		delay := modelRetryBaseDelay * time.Duration(1<<(attempt-1))
		if s.log != nil {
			s.log.Warn("model request failed, retrying",
				"attempt", attempt, "status", status, "delay", delay,
				"err", truncate(err.Error(), 240))
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
	return "", lastErr
}

func retryableModelAttempt(status int, err error) bool {
	if err == nil {
		return false
	}
	// Transport errors/timeouts surface with status 0; malformed 2xx replies are
	// also worth retrying once rather than discarding the whole AI task.
	if status == 0 || status == http.StatusRequestTimeout ||
		status == http.StatusTooManyRequests || status >= http.StatusInternalServerError ||
		(status >= 200 && status < 300) {
		return true
	}
	return false
}

// recordUsage accumulates one response's token counts. Providers without a
// usage block still count the request.
func (s *Service) recordUsage(u tokenUsage) {
	if s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.store.AddAIUsage(ctx, time.Now().Format("2006-01-02"),
		u.PromptTokens, u.CompletionTokens, u.TotalTokens); err != nil {
		s.log.Debug("record ai usage", "err", err)
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func stripFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

// PromptsFingerprint is a short hash of the prompts. Cache keys include it, so
// editing a prompt invalidates old results without a manual version bump.
func PromptsFingerprint() string {
	sum := sha256.Sum256([]byte(systemPrompt + "\x00" + rankPrompt + "\x00" + batchPrompt))
	return hex.EncodeToString(sum[:])[:8]
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

const systemPrompt = `你是一个音乐元数据清洗器。输入是音源提供的原始信息,你要把它还原成干净的艺人、歌名、专辑。

输入字段:title(原始标题)、uploader(来源提供的艺人或提供者信息)、duration(秒)、upload_date、tags、description(截断)。

规则:
1. 标题形如 "艺人 - 歌名" 或 "艺人《歌名》" 时,拆分出艺人。
2. 删除常见修饰与冗余内容:Official Video/Music Video/MV/Lyric Video/歌词版/高清/4K/HQ/完整版/Audio/免费订阅等。
3. 删除来源名称在标题里的重复、日期、括号里的画质或时长提示。
4. feat./ft./& 后面的合作艺人保留在 title 里。
5. 保持原语言,不要翻译、不要音译、不要补全你不知道的信息。
6. artist 优先用来源提供的艺人信息中可信的名字。
7. album:用你的音乐知识判断这首录音室作品所属的专辑。确定就填,不确定就留空。
8. year:该作品首次发行的年份。确定就填四位数字,不确定填 0。
9. 无法判断的字段返回空字符串/0,不要编造;宁可留空也不要猜错。
10. 标题里同时出现中文名和它的英文译名时(如「晴天 Sunny Day」「七里香 Orange Jasmine」),只保留中文部分。
11. confidence 是 0 到 1 的小数,表示你对 artist 与 title 的把握。

只输出 JSON,不要解释,不要 Markdown:
{"artist":"","title":"","album":"","year":0,"confidence":0.0}`

const rankPrompt = `你是音乐搜索结果的排序器。输入:
- query: 用户搜索的词
- order: 用户配置的音源优先顺序,例如 ["src_a","src_b"]
- candidates: 候选列表,每项有 key、source、title、artist、duration

排序规则,从高到低:
1. source 为 "local" 的候选是用户已经下载的歌,永远排在最前面。
2. 其余候选先按 order 里的音源顺序分组,order 里靠前的音源优先。
3. 同一音源内,按与 query 的匹配度和质量排序:原曲/官方音频 > 高质量上传 > 翻唱/现场/remix/加速版。
4. 与 query 明显无关的候选不要放进结果;重复上传的同一首歌保留最好的。
5. 不同音源里的同一首歌可以都保留,按上面的顺序排。

重命名(重要):
- 给每个保留的候选一个干净的 artist 和 title。
- 去掉 Official Video / MV / 歌词版 / 4K / 无损 / Hi-Res / 括号里的画质与时长说明。
- artist 用来源信息或标题里可信的艺人名。
- 保持原语言,不要翻译、不要编造;无法判断就返回空字符串。

只输出 JSON,不要解释,不要 Markdown:
{"order":[{"key":"src:xxxx","artist":"周杰伦","title":"夜曲"},{"key":"other:yyyy","artist":"","title":""}]}
`

const batchPrompt = `你是音乐元数据清洗器。输入是一批曲目(JSON 数组),每项字段:
- id、source:曲目 id 与来源音源
- title:当前歌名(可能已经比较干净)
- artist:当前艺人(可能包含来源提供的原始信息,不可信)
- originalTitle:音源返回的原始标题(可能含修饰词)
- uploader:来源提供的艺人或提供者信息
- description:来源简介(可能写明首唱、原唱、翻唱或演唱者,可能为空)
- duration:时长(秒)

目标:为每条录音给出干净、可信的 artist / title / album / year。

规则:
1. artist 必须是「这条录音的演唱者」:
   - 不要返回冗长原始标题、简介原文、来源修饰语或标题原文。
   - title / originalTitle 形如 "艺人 - 歌名"、"艺人《歌名》" 时,拆分出艺人。
   - title / originalTitle / description 出现 "演唱:/歌手:/翻唱:/cover by" 时,以它指明的本次录音演唱者为准;出现 "首唱:/原唱:" 时只作参考,不要把原唱者当成本次录音的艺人。
   - uploader 是没有更明确演唱者时的来源艺人或提供者信息,artist 取其中去掉日期和修饰后的名字。
   - 只有实在无法判断时才留空,不要编造,也不要把整段标题塞进 artist。
2. title 是干净歌名:
   - 去掉 Official Video / MV / 歌词版 / 4K / Hi-Res / 无损 / 完整版 / 直播回放 / 修饰词 / 画质 / 日期 / 话题标签。
   - 保留 feat./ft./& 后面的合作艺人。
   - 中英译名同时出现时只保留中文。
   - 不要用艺人名代替歌名;如果 title 只是艺人名,尽量从 artist / originalTitle 里找《...》或 " - " 后面的歌名。
3. album:用你的音乐知识判断这条录音所属专辑;翻唱、现场没有正式专辑时留空。不确定留空。
4. year:这条录音首次发行年份,确定才填四位数字,不确定填 0。
5. 保持原语言,不要翻译、不要音译。
6. 必须原样返回每个输入 id,不得新增、不得删除;不确定的字段返回空字符串/0。

示例:
输入:{"id":"1","source":"plugin_a","title":"採紅菱","artist":"超好聽｜《採紅菱》🎶 江南水鄉…｜懷舊金曲","originalTitle":"超好聽｜《採紅菱》🎶 江南水鄉最甜蜜的經典情歌！…","uploader":"金曲再現GoldenSong","description":"改編填詞:陳蝶衣｜作曲:姚敏｜首唱:夏丹、江宏｜翻唱:金曲再現","duration":238}
输出:{"id":"1","artist":"金曲再現","title":"採紅菱","album":"","year":0}
输入:{"id":"2","source":"plugin_b","title":"舞女泪","artist":"脏手指·《舞女泪》这现场音乐太洗脑了","duration":176}
输出:{"id":"2","artist":"脏手指","title":"舞女泪","album":"","year":0}

只输出 JSON,不要解释,不要 Markdown:
{"items":[{"id":"...","artist":"...","title":"...","album":"...","year":0}]}
`

const lyricTranslatePromptFormat = `你是歌词翻译器。输入是 JSON: {"lines": ["..."]},是一首歌逐行拆开的歌词(已去掉时间轴)。

任务:把每一行翻译成%s,供"原文 + 译文"的双语歌词使用。

规则:
1. 只输出 JSON,不要解释,不要 Markdown:{"translations":["...","..."]}
2. translations 的长度必须与 lines 完全一致,顺序一一对应,不得合并、不得拆分行。
3. 已经是目标语言(%s)的行,在对应位置返回空字符串 ""。
4. 纯语气词、拟声词、无人声标记(如 "♪"、"...")以及制作信息(作词/作曲/编曲等)返回空字符串。
5. 人名、歌名、专有名词用常见通行译法;拿不准就音译。
6. 不要输出时间轴,不要改写原文,不要加注解释,译文里不要带换行。
7. 保留原文的语气与语种风格,不要自作主张润色或扩写。
8. 每行开头的 [...] 是演唱者/声部标签(如 [Singer A][Chorus]),译文必须原样保留同一个标签开头,不要翻译、改写或删除。`

func lyricTranslatePromptFor(targetName string) string {
	targetName = strings.TrimSpace(targetName)
	if targetName == "" {
		targetName = "简体中文"
	}
	return fmt.Sprintf(lyricTranslatePromptFormat, targetName, targetName)
}
