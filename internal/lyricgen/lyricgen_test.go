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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func newTestService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st, make([]byte, 32), slog.New(slog.NewTextHandler(io.Discard, nil)))
	return svc, st
}

func TestSaveValidationEncryptionAndKeyRules(t *testing.T) {
	ctx := context.Background()
	svc, st := newTestService(t)
	const apiKeyPlain = "sk-super-secret-value"

	if err := svc.Save(ctx, true, "ftp://example.com/v1", "model", apiKeyPlain, "", false); err == nil {
		t.Fatal("expected invalid URL error")
	}
	if err := svc.Save(ctx, true, "https://example.com/v1", "  ", apiKeyPlain, "", false); err == nil {
		t.Fatal("expected empty model error")
	}

	if err := svc.Save(ctx, true, "https://example.com/v1/", "model-a", apiKeyPlain, "  ", false); err != nil {
		t.Fatalf("save: %v", err)
	}
	cfg, err := svc.Settings(ctx)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	if !cfg.Enabled || cfg.BaseURL != "https://example.com/v1" || cfg.Model != "model-a" || cfg.APIKey != apiKeyPlain {
		t.Fatalf("settings = %+v", cfg)
	}
	if cfg.Prompt != DefaultPrompt {
		t.Fatalf("prompt = %q", cfg.Prompt)
	}

	rawKey, _, err := st.Setting(ctx, keyAPIKey)
	if err != nil {
		t.Fatal(err)
	}
	if rawKey == "" || strings.Contains(rawKey, apiKeyPlain) {
		t.Fatalf("stored key should be encrypted, got %q", rawKey)
	}
	blob, err := base64.StdEncoding.DecodeString(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := auth.Decrypt(svc.key, blob)
	if err != nil || plain != apiKeyPlain {
		t.Fatalf("decrypt stored key = %q, %v", plain, err)
	}

	pub, err := svc.PublicSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !pub.HasKey || pub.Enabled != cfg.Enabled || pub.BaseURL != cfg.BaseURL || pub.Model != cfg.Model ||
		pub.Prompt != cfg.Prompt {
		t.Fatalf("public = %+v", pub)
	}
	encodedPub, _ := json.Marshal(pub)
	if strings.Contains(string(encodedPub), apiKeyPlain) || strings.Contains(string(encodedPub), "apiKey") {
		t.Fatalf("public settings leak key: %s", encodedPub)
	}
	if !svc.Enabled(ctx) || svc.Model(ctx) != "model-a" {
		t.Fatal("service should be enabled with model-a")
	}

	// Blank key with same endpoint keeps the stored key.
	if err := svc.Save(ctx, true, "https://example.com/v1", "model-b", "   ", "自定义提示词", false); err != nil {
		t.Fatalf("save blank same url: %v", err)
	}
	cfg, _ = svc.Settings(ctx)
	if cfg.APIKey != apiKeyPlain || cfg.Model != "model-b" || cfg.Prompt != "自定义提示词" {
		t.Fatalf("settings after blank-key save = %+v", cfg)
	}

	// A new endpoint with a blank key clears the old key.
	if err := svc.Save(ctx, true, "https://other.example.com/v1", "model-b", "", "", false); err != nil {
		t.Fatalf("save new url: %v", err)
	}
	cfg, _ = svc.Settings(ctx)
	if cfg.APIKey != "" || svc.Enabled(ctx) {
		t.Fatalf("new endpoint kept old key: %+v", cfg)
	}
	if cfg.Prompt != DefaultPrompt {
		t.Fatalf("defaults not applied: %+v", cfg)
	}

	// Save a key again, then explicitly clear it.
	if err := svc.Save(ctx, true, "https://other.example.com/v1", "model-b", apiKeyPlain, "", false); err != nil {
		t.Fatal(err)
	}
	if err := svc.Save(ctx, true, "https://other.example.com/v1", "model-b", "new-key", "", true); err != nil {
		t.Fatal(err)
	}
	cfg, _ = svc.Settings(ctx)
	if cfg.APIKey != "" {
		t.Fatalf("clearKey did not clear key: %+v", cfg)
	}
}

type modelCall struct {
	Format string
	Data   []byte
}

type modelResponder func(callIndex int, format string) (status int, body string)

func startModelServer(t *testing.T, respond modelResponder) (*httptest.Server, *[]modelCall) {
	t.Helper()
	calls := &[]modelCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode model request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		call := modelCall{}
		if len(payload.Messages) >= 2 {
			var parts []struct {
				Type       string `json:"type"`
				InputAudio struct {
					Data   string `json:"data"`
					Format string `json:"format"`
				} `json:"input_audio"`
			}
			if err := json.Unmarshal(payload.Messages[1].Content, &parts); err != nil {
				t.Errorf("decode parts: %v", err)
			}
			for _, p := range parts {
				if p.Type == "input_audio" {
					call.Format = p.InputAudio.Format
					decoded, err := base64.StdEncoding.DecodeString(p.InputAudio.Data)
					if err != nil {
						t.Errorf("decode audio: %v", err)
					}
					call.Data = decoded
				}
			}
		}
		idx := len(*calls)
		*calls = append(*calls, call)

		status := http.StatusOK
		body := `{"choices":[{"message":{"content":"[00:01.00]ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
		if respond != nil {
			s, b := respond(idx, call.Format)
			if s != 0 {
				status = s
			}
			if b != "" {
				body = b
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

type rig struct {
	t           *testing.T
	svc         *Service
	st          *store.Store
	sourcePath  string
	sourceBytes []byte
	sourceInfo  audioInfo
	ffmpegFn    func(args []string) (string, error)
	calls       [][]string
}

func newRig(t *testing.T, sourceName string, info audioInfo) *rig {
	t.Helper()
	svc, st := newTestService(t)
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, sourceName)
	data := []byte("source-audio-bytes-" + sourceName)
	if err := os.WriteFile(sourcePath, data, 0o640); err != nil {
		t.Fatal(err)
	}
	r := &rig{
		t:           t,
		svc:         svc,
		st:          st,
		sourcePath:  sourcePath,
		sourceBytes: data,
		sourceInfo:  info,
	}
	r.svc.probeAudio = r.probe
	r.svc.ffmpegRun = r.ffmpeg
	return r
}

func (r *rig) probe(_ context.Context, path string) (audioInfo, error) {
	if path == r.sourcePath {
		return r.sourceInfo, nil
	}
	return audioInfo{}, fmt.Errorf("unexpected probe path %s", path)
}

func (r *rig) ffmpeg(ctx context.Context, args []string) (string, error) {
	r.calls = append(r.calls, append([]string(nil), args...))
	if r.ffmpegFn != nil {
		return r.ffmpegFn(args)
	}
	return r.defaultFFmpeg(args)
}

func (r *rig) defaultFFmpeg(args []string) (string, error) {
	out := args[len(args)-1]
	if out != "-" {
		if err := os.WriteFile(out, []byte("fake-encoded-"+filepath.Ext(out)), 0o600); err != nil {
			return "", err
		}
	}
	return "", nil
}

func (r *rig) saveModel(url string) {
	r.t.Helper()
	if err := r.svc.Save(context.Background(), true, url, "audio-model", "sk-test-key", "", false); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) assertSourceUnchanged() {
	r.t.Helper()
	got, err := os.ReadFile(r.sourcePath)
	if err != nil {
		r.t.Fatalf("read source: %v", err)
	}
	if !bytes.Equal(got, r.sourceBytes) {
		r.t.Fatalf("source file changed: got %q want %q", got, r.sourceBytes)
	}
}

func assertTempDirsRemoved(t *testing.T, calls [][]string) {
	t.Helper()
	seen := map[string]bool{}
	for _, args := range calls {
		for _, a := range args {
			if a == "" || a == "-" {
				continue
			}
			dir := filepath.Dir(a)
			if strings.HasPrefix(filepath.Base(dir), "lyricgen-") {
				seen[dir] = true
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("expected at least one lyricgen temp dir in ffmpeg args")
	}
	for dir := range seen {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("temp dir %s was not removed (err=%v)", dir, err)
		}
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func inputArg(args []string) string {
	return argAfter(args, "-i")
}

func findFFmpegCall(calls [][]string, match func([]string) bool) []string {
	for _, args := range calls {
		if match(args) {
			return args
		}
	}
	return nil
}

func filterFFmpegCalls(calls [][]string, match func([]string) bool) [][]string {
	var out [][]string
	for _, args := range calls {
		if match(args) {
			out = append(out, args)
		}
	}
	return out
}

func TestGenerateRequestStructureAndFenceStripping(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 180})

	var gotModel, gotAuth, gotSystem, gotText, gotAudioFormat string
	var gotAudioData []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/v1/chat/completions" {
			t.Errorf("request = %s %s", req.Method, req.URL.Path)
		}
		gotAuth = req.Header.Get("Authorization")
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			http.Error(w, "bad body", 400)
			return
		}
		gotModel = body.Model
		if len(body.Messages) != 2 {
			t.Errorf("messages = %d", len(body.Messages))
			return
		}
		if err := json.Unmarshal(body.Messages[0].Content, &gotSystem); err != nil {
			t.Errorf("system content: %v", err)
		}
		var parts []struct {
			Type       string `json:"type"`
			Text       string `json:"text"`
			InputAudio struct {
				Data   string `json:"data"`
				Format string `json:"format"`
			} `json:"input_audio"`
		}
		if err := json.Unmarshal(body.Messages[1].Content, &parts); err != nil {
			t.Errorf("user content: %v", err)
			return
		}
		if len(parts) != 2 || parts[0].Type != "text" || parts[1].Type != "input_audio" {
			t.Errorf("user parts = %+v", parts)
			return
		}
		gotText = parts[0].Text
		gotAudioFormat = parts[1].InputAudio.Format
		decoded, err := base64.StdEncoding.DecodeString(parts[1].InputAudio.Data)
		if err != nil {
			t.Errorf("decode audio data: %v", err)
		}
		gotAudioData = decoded
		resp, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{"content": "```lrc\n[00:01.00]你好世界\n```"},
			}},
			"usage": map[string]any{"prompt_tokens": 120, "completion_tokens": 30, "total_tokens": 150},
		})
		_, _ = w.Write(resp)
	}))
	defer server.Close()

	if err := r.svc.Save(ctx, true, server.URL+"/v1", "audio-model", "sk-test-key", "只输出歌词", false); err != nil {
		t.Fatal(err)
	}

	got, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "晴天", "周杰伦")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if got != "[00:01.00]你好世界" {
		t.Fatalf("lyrics = %q", got)
	}
	if preprocess != PreprocessSourceDirect || fallback != "" {
		t.Fatalf("preprocess=%q fallback=%q", preprocess, fallback)
	}
	if gotModel != "audio-model" || gotAuth != "Bearer sk-test-key" || gotSystem != "只输出歌词" {
		t.Fatalf("model=%q auth=%q system=%q", gotModel, gotAuth, gotSystem)
	}
	if gotText != "歌名：晴天 艺人：周杰伦 时长：3:00" {
		t.Fatalf("user text = %q", gotText)
	}
	if gotAudioFormat != "m4a" {
		t.Fatalf("format = %q", gotAudioFormat)
	}
	if string(gotAudioData) != "fake-encoded-.m4a" {
		t.Fatalf("audio data = %q, want encoded m4a bytes", gotAudioData)
	}
	if string(gotAudioData) == string(r.sourceBytes) {
		t.Fatal("source bytes must not be sent directly")
	}
	aac := findFFmpegCall(r.calls, func(args []string) bool { return containsArg(args, "aac") })
	if aac == nil {
		t.Fatal("AAC encode call missing")
	}
	if inputArg(aac) != r.sourcePath {
		t.Fatalf("AAC input = %q, want source", inputArg(aac))
	}
	if argAfter(aac, "-ac") != "1" || argAfter(aac, "-b:a") != "128k" || !containsArg(aac, "+faststart") {
		t.Fatalf("AAC args = %v", aac)
	}
	if strings.Contains(strings.Join(aac, " "), "48k") || strings.Contains(strings.Join(aac, " "), "libmp3lame") {
		t.Fatalf("unexpected legacy encode args: %v", aac)
	}
	r.assertSourceUnchanged()
	assertTempDirsRemoved(t, r.calls)

	pub, err := r.svc.PublicSettings(ctx)
	if err != nil || pub.Usage.Requests != 1 || pub.Usage.TodayRequests != 1 ||
		pub.Usage.PromptTokens != 120 || pub.Usage.CompletionTokens != 30 || pub.Usage.TotalTokens != 150 {
		t.Fatalf("usage = %+v, %v", pub.Usage, err)
	}
}

func TestGenerateArrayContentAndEmptyResults(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 100})

	var response string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()
	if err := r.svc.Save(ctx, true, server.URL, "audio-model", "sk-test-key", "", false); err != nil {
		t.Fatal(err)
	}

	response = `{"choices":[{"message":{"content":[{"type":"text","text":"[00:00.50]第一行\n"},{"type":"text","text":"[00:02.00]第二行"}]}}]}`
	got, err := r.svc.Generate(ctx, r.sourcePath, "t", "a")
	if err != nil || got != "[00:00.50]第一行\n[00:02.00]第二行" {
		t.Fatalf("array content = %q, %v", got, err)
	}

	for _, resp := range []string{
		`{"choices":[{"message":{"content":""}}]}`,
		`{"choices":[{"message":{"content":"  \n  "}}]}`,
		"{\"choices\":[{\"message\":{\"content\":\"```\\n```\"}}]}",
		`{"choices":[]}`,
	} {
		response = resp
		if _, err := r.svc.Generate(ctx, r.sourcePath, "t", "a"); err == nil || err.Error() != "模型未返回歌词内容" {
			t.Fatalf("response %s: err = %v", resp, err)
		}
	}
}

func TestGenerateNon2xxRedactsKeyAndCapsLength(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 100})
	const secret = "sk-do-not-leak-123456"
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("provider failed with key " + secret + " " + strings.Repeat("x", 2000)))
	}))
	defer server.Close()
	if err := r.svc.Save(ctx, true, server.URL, "audio-model", secret, "", false); err != nil {
		t.Fatal(err)
	}
	_, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "t", "a")
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("500 should not retry, calls = %d", calls)
	}
	if preprocess != PreprocessSourceDirect || fallback != "" {
		t.Fatalf("preprocess=%q fallback=%q", preprocess, fallback)
	}
	msg := err.Error()
	if strings.Contains(msg, secret) {
		t.Fatalf("error leaked secret: %q", msg)
	}
	if len([]byte(msg)) > 512 {
		t.Fatalf("error is %d bytes, want <= 512", len([]byte(msg)))
	}
	if !strings.Contains(msg, "500") {
		t.Fatalf("error missing status: %q", msg)
	}
}

func TestGenerateMissingBinariesAndSourceErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("ffprobe missing", func(t *testing.T) {
		svc, _ := newTestService(t)
		modelSrv, calls := startModelServer(t, nil)
		if err := svc.Save(ctx, true, modelSrv.URL, "audio-model", "sk-test-key", "", false); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(t.TempDir(), "song.mp3")
		if err := os.WriteFile(src, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		svc.lookPath = func(string) (string, error) { return "", errors.New("not found") }
		_, preprocess, _, err := svc.GenerateWithInfo(ctx, src, "t", "a")
		if err == nil || !strings.Contains(err.Error(), "ffprobe") {
			t.Fatalf("err = %v, want ffprobe error", err)
		}
		if preprocess != "" {
			t.Fatalf("preprocess = %q, want empty on probe error", preprocess)
		}
		if len(*calls) != 0 {
			t.Fatalf("model called %d times", len(*calls))
		}
	})

	t.Run("ffmpeg missing", func(t *testing.T) {
		r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 100})
		r.svc.ffmpegRun = r.svc.defaultFFmpeg
		r.svc.lookPath = func(string) (string, error) { return "", errors.New("not found") }
		modelSrv, calls := startModelServer(t, nil)
		r.saveModel(modelSrv.URL)
		_, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "t", "a")
		if err == nil || !strings.Contains(err.Error(), "ffmpeg") {
			t.Fatalf("err = %v, want ffmpeg error", err)
		}
		if preprocess != PreprocessSourceDirect || fallback != "" {
			t.Fatalf("preprocess=%q fallback=%q", preprocess, fallback)
		}
		if len(*calls) != 0 {
			t.Fatalf("model called %d times", len(*calls))
		}
	})

	t.Run("ffmpeg transcode failure", func(t *testing.T) {
		r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 100})
		r.ffmpegFn = func(args []string) (string, error) {
			return "Invalid data found when processing input", errors.New("exit status 1")
		}
		modelSrv, calls := startModelServer(t, nil)
		r.saveModel(modelSrv.URL)
		_, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "t", "a")
		if err == nil || !strings.Contains(err.Error(), "音频转码失败") {
			t.Fatalf("err = %v, want transcode failure", err)
		}
		if preprocess != PreprocessSourceDirect || fallback != "" {
			t.Fatalf("preprocess=%q fallback=%q", preprocess, fallback)
		}
		if len(*calls) != 0 {
			t.Fatalf("model called %d times", len(*calls))
		}
	})
}

func TestGenerateValidationErrors(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService(t)
	missing := filepath.Join(t.TempDir(), "missing.mp3")
	if _, err := svc.Generate(ctx, missing, "t", "a"); err == nil {
		t.Fatal("expected configuration error")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("should not be called")
	}))
	defer server.Close()
	if err := svc.Save(ctx, false, server.URL, "audio-model", "sk-test-key", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Generate(ctx, missing, "t", "a"); err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("err = %v", err)
	}
	if err := svc.Save(ctx, true, server.URL, "audio-model", "sk-test-key", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Generate(ctx, missing, "t", "a"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("err = %v", err)
	}
	if _, err := svc.Generate(ctx, "", "t", "a"); err == nil || !strings.Contains(err.Error(), "为空") {
		t.Fatalf("empty path err = %v", err)
	}

	// Network errors must not include a full URL with a query credential.
	r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 100})
	if err := r.svc.Save(ctx, true, "http://127.0.0.1:1/v1?key=query-secret", "audio-model", "sk-test-key", "", false); err != nil {
		t.Fatal(err)
	}
	_, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "t", "a")
	if err == nil {
		t.Fatal("expected network error")
	}
	if preprocess != PreprocessSourceDirect || fallback != "" {
		t.Fatalf("preprocess=%q fallback=%q", preprocess, fallback)
	}
	if strings.Contains(err.Error(), "query-secret") || strings.Contains(err.Error(), "http://") {
		t.Fatalf("network error leaked URL: %v", err)
	}
}

func TestGenerateMP3RetryOnRejectedM4A(t *testing.T) {
	ctx := context.Background()

	t.Run("source fallback retry keeps low bitrate cap", func(t *testing.T) {
		r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 96000, Duration: 200})
		modelSrv, calls := startModelServer(t, func(idx int, format string) (int, string) {
			if idx == 0 && format == "m4a" {
				return http.StatusBadRequest, "m4a not supported"
			}
			return 0, ""
		})
		r.saveModel(modelSrv.URL)

		lyrics, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "t", "a")
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if lyrics != "[00:01.00]ok" || preprocess != PreprocessSourceDirect || fallback != "" {
			t.Fatalf("lyrics=%q preprocess=%q fallback=%q", lyrics, preprocess, fallback)
		}
		if len(*calls) != 2 || (*calls)[0].Format != "m4a" || (*calls)[1].Format != "mp3" {
			t.Fatalf("model calls = %+v", *calls)
		}
		if string((*calls)[1].Data) != "fake-encoded-.mp3" {
			t.Fatalf("mp3 data = %q", (*calls)[1].Data)
		}
		aacCalls := filterFFmpegCalls(r.calls, func(args []string) bool { return containsArg(args, "aac") })
		if len(aacCalls) != 1 || argAfter(aacCalls[0], "-b:a") != "96k" {
			t.Fatalf("AAC calls = %v", aacCalls)
		}
		mp3Calls := filterFFmpegCalls(r.calls, func(args []string) bool { return containsArg(args, "libmp3lame") })
		if len(mp3Calls) != 1 || argAfter(mp3Calls[0], "-b:a") != "96k" || argAfter(mp3Calls[0], "-ac") != "1" || inputArg(mp3Calls[0]) != r.sourcePath {
			t.Fatalf("mp3 calls = %v", mp3Calls)
		}
		r.assertSourceUnchanged()
		assertTempDirsRemoved(t, r.calls)
	})

}

func TestGenerateReturnsMetadataAndCleansUpOnModelFailure(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 100})
	modelSrv, calls := startModelServer(t, func(idx int, format string) (int, string) {
		return http.StatusInternalServerError, "provider boom"
	})
	r.saveModel(modelSrv.URL)

	lyrics, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "t", "a")
	if err == nil {
		t.Fatal("expected model error")
	}
	if lyrics != "" || preprocess != PreprocessSourceDirect || fallback != "" {
		t.Fatalf("lyrics=%q preprocess=%q fallback=%q", lyrics, preprocess, fallback)
	}
	if len(*calls) != 1 {
		t.Fatalf("model calls = %d", len(*calls))
	}
	r.assertSourceUnchanged()
	assertTempDirsRemoved(t, r.calls)
}

func TestGenerateLoggingMetadataAndRedaction(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 100})
	var buf bytes.Buffer
	r.svc.log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	const secret = "sk-log-secret-key"
	modelSrv, _ := startModelServer(t, func(idx int, format string) (int, string) {
		return http.StatusInternalServerError, "provider echoed " + secret + " provider-detail"
	})
	if err := r.svc.Save(ctx, true, modelSrv.URL, "audio-model", secret, "", false); err != nil {
		t.Fatal(err)
	}
	_, preprocess, fallback, err := r.svc.GenerateWithInfo(ctx, r.sourcePath, "t", "a")
	if err == nil {
		t.Fatal("expected model error")
	}
	if preprocess != PreprocessSourceDirect || fallback != "" {
		t.Fatalf("preprocess=%q fallback=%q", preprocess, fallback)
	}
	logs := buf.String()
	if !strings.Contains(logs, "preprocess=source_direct") {
		t.Fatalf("log missing preprocess: %s", logs)
	}
	if strings.Contains(logs, secret) {
		t.Fatalf("log leaked secret: %s", logs)
	}
	if strings.Contains(logs, "http://") || strings.Contains(logs, modelSrv.URL) {
		t.Fatalf("log leaked URL: %s", logs)
	}
}

func TestTargetAACBitrateRules(t *testing.T) {
	cases := []struct {
		name string
		info audioInfo
		want int
	}{
		{"lossless pcm", audioInfo{CodecName: "pcm_s16le", BitRate: 32000}, 128},
		{"lossless flac", audioInfo{CodecName: "flac"}, 128},
		{"lossless alac low bitrate", audioInfo{CodecName: "alac", BitRate: 64000}, 128},
		{"lossless wavpack", audioInfo{CodecName: "wavpack"}, 128},
		{"lossless ape", audioInfo{CodecName: "ape"}, 128},
		{"lossless tta", audioInfo{CodecName: "tta"}, 128},
		{"lossless tak", audioInfo{CodecName: "tak"}, 128},
		{"lossless mlp", audioInfo{CodecName: "mlp"}, 128},
		{"lossless truehd", audioInfo{CodecName: "truehd"}, 128},
		{"lossy low bitrate no upscale", audioInfo{CodecName: "mp3", BitRate: 64000}, 64},
		{"lossy 96k", audioInfo{CodecName: "aac", BitRate: 96000}, 96},
		{"lossy floor fractional kbps", audioInfo{CodecName: "mp3", BitRate: 127999}, 127},
		{"lossy exactly 128k", audioInfo{CodecName: "mp3", BitRate: 128000}, 128},
		{"lossy just over 128k", audioInfo{CodecName: "mp3", BitRate: 128001}, 128},
		{"lossy 320k capped", audioInfo{CodecName: "mp3", BitRate: 320000}, 128},
		{"lossy unknown bitrate", audioInfo{CodecName: "ogg"}, 128},
		{"lossy zero bitrate", audioInfo{CodecName: "aac", BitRate: 0}, 128},
		{"lossy tiny bitrate floors to 1", audioInfo{CodecName: "mp3", BitRate: 500}, 1},
		{"lossless uppercase codec", audioInfo{CodecName: "FLAC"}, 128},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := targetAACBitrate(tc.info); got != tc.want {
				t.Fatalf("targetAACBitrate(%+v) = %d, want %d", tc.info, got, tc.want)
			}
		})
	}
}

func TestIsLosslessCodec(t *testing.T) {
	lossless := []string{"pcm_s16le", "pcm_s24le", "pcm_f32le", "PCM_U8", "flac", "alac", "wavpack", "ape", "tta", "tak", "mlp", "truehd"}
	for _, c := range lossless {
		if !isLosslessCodec(c) {
			t.Errorf("isLosslessCodec(%q) = false, want true", c)
		}
	}
	lossy := []string{"mp3", "aac", "vorbis", "opus", "wmav2", ""}
	for _, c := range lossy {
		if isLosslessCodec(c) {
			t.Errorf("isLosslessCodec(%q) = true, want false", c)
		}
	}
}

func TestParseFFProbeOutput(t *testing.T) {
	data := []byte(`{
		"streams": [{
			"codec_name": "mp3",
			"sample_rate": "44100",
			"channels": 2,
			"bit_rate": "96000"
		}],
		"format": {
			"duration": "123.5",
			"bit_rate": "320000"
		}
	}`)
	info, err := parseFFProbeOutput(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.CodecName != "mp3" || info.SampleRate != 44100 || info.Channels != 2 || info.BitRate != 96000 || info.Duration != 123.5 {
		t.Fatalf("info = %+v", info)
	}
	if info.BitRate == 320000 {
		t.Fatal("must use audio stream bit_rate, not container format bit_rate")
	}

	// Stream duration takes precedence over format duration.
	data = []byte(`{
		"streams": [{"codec_name": "flac", "sample_rate": "48000", "channels": "1", "bit_rate": "N/A", "duration": "200.25"}],
		"format": {"duration": "999"}
	}`)
	info, err = parseFFProbeOutput(data)
	if err != nil {
		t.Fatalf("parse second: %v", err)
	}
	if info.CodecName != "flac" || info.SampleRate != 48000 || info.Channels != 1 || info.BitRate != 0 || info.Duration != 200.25 {
		t.Fatalf("info = %+v", info)
	}

	if _, err := parseFFProbeOutput([]byte(`{"streams":[]}`)); err == nil {
		t.Fatal("expected no-audio-stream error")
	}
	if _, err := parseFFProbeOutput([]byte(`not json`)); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestShouldRetryWithMP3(t *testing.T) {
	for _, status := range []int{400, 406, 415, 422} {
		if !shouldRetryWithMP3(status) {
			t.Errorf("status %d should retry with mp3", status)
		}
	}
	for _, status := range []int{0, 401, 403, 404, 429, 500, 502} {
		if shouldRetryWithMP3(status) {
			t.Errorf("status %d must not retry with mp3", status)
		}
	}
}

func TestDefaultPromptLanguagePunctuationAndSpeakers(t *testing.T) {
	for _, want := range []string{
		"完全不要出现任何标点符号",
		"气口、换气或短语停顿一律用空格分隔",
		"英文及拉丁字母歌词保留单词之间的正常空格",
		"遵循传统歌词的换行方式",
		"语义上完整的一句占一行",
		"不要给任何行加上 [艺人名]、[Singer A] 等标签",
		"无词哼唱",
		"按完整歌词句或自然乐句分行",
	} {
		if !strings.Contains(DefaultPrompt, want) {
			t.Errorf("DefaultPrompt missing %q", want)
		}
	}
	for _, unwanted := range []string{"只用逗号分隔", "中文全角逗号", "英文半角逗号", "补齐对应语言的逗号"} {
		if strings.Contains(DefaultPrompt, unwanted) || strings.Contains(referenceInstruction, unwanted) {
			t.Errorf("prompt still contains obsolete punctuation rule %q", unwanted)
		}
	}
	if !strings.Contains(referenceInstruction, "标点一律去除") || !strings.Contains(referenceInstruction, "用空格分隔气口") {
		t.Errorf("referenceInstruction missing no-punctuation spacing rule")
	}
}

func TestBuildUserTextDuration(t *testing.T) {
	cases := []struct {
		duration float64
		want     string
	}{
		{180, "歌名：晴天 艺人：周杰伦 时长：3:00"},
		{65.4, "歌名：晴天 艺人：周杰伦 时长：1:05"},
		{3725, "歌名：晴天 艺人：周杰伦 时长：1:02:05"},
		{0, "歌名：晴天 艺人：周杰伦"},
	}
	for _, tc := range cases {
		if got := buildUserText("晴天", "周杰伦", tc.duration, ""); got != tc.want {
			t.Errorf("duration %v: got %q, want %q", tc.duration, got, tc.want)
		}
	}
	if got := buildUserText("晴天", "  ", 180, ""); got != "歌名：晴天 时长：3:00" {
		t.Errorf("missing artist: got %q", got)
	}
}

func TestStripFences(t *testing.T) {
	if got := stripFences("```lrc\n[00:00.00]a\n```\n"); got != "[00:00.00]a" {
		t.Fatalf("stripFences = %q", got)
	}
	if got := stripFences("  [00:00.00]a  "); got != "[00:00.00]a" {
		t.Fatalf("stripFences plain = %q", got)
	}
}

func TestGenerateResponsesProtocol(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 180})
	var gotPath, gotModel, gotInstructions, gotText, gotAudioURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		gotPath = req.URL.Path
		if req.Method != http.MethodPost || req.URL.Path != "/v1/responses" {
			t.Errorf("request = %s %s", req.Method, req.URL.Path)
		}
		var body struct {
			Model        string `json:"model"`
			Instructions string `json:"instructions"`
			Input        []struct {
				Role    string `json:"role"`
				Content []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					AudioURL string `json:"audio_url"`
				} `json:"content"`
			} `json:"input"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			http.Error(w, "bad body", 400)
			return
		}
		gotModel, gotInstructions = body.Model, body.Instructions
		if len(body.Input) != 1 || len(body.Input[0].Content) != 2 {
			t.Errorf("input = %+v", body.Input)
			return
		}
		gotText = body.Input[0].Content[0].Text
		gotAudioURL = body.Input[0].Content[1].AudioURL
		if body.Input[0].Content[0].Type != "input_text" || body.Input[0].Content[1].Type != "input_audio" {
			t.Errorf("content types = %+v", body.Input[0].Content)
		}
		_, _ = w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"` + "```lrc\\n[00:01.00]你好世界\\n```" + `"}]}],"usage":{"input_tokens":200,"output_tokens":50,"total_tokens":250}}`))
	}))
	defer server.Close()

	if err := r.svc.SaveWithProtocol(ctx, true, server.URL+"/v1", "gpt-6.3-astra", "sk-test-key", "只输出歌词", false, ProtocolResponses); err != nil {
		t.Fatal(err)
	}
	cfg, err := r.svc.Settings(ctx)
	if err != nil || cfg.Protocol != ProtocolResponses {
		t.Fatalf("settings protocol = %+v, %v", cfg, err)
	}
	pub, err := r.svc.PublicSettings(ctx)
	if err != nil || pub.Protocol != ProtocolResponses {
		t.Fatalf("public protocol = %+v, %v", pub, err)
	}
	got, err := r.svc.Generate(ctx, r.sourcePath, "晴天", "周杰伦")
	if err != nil || got != "[00:01.00]你好世界" {
		t.Fatalf("generate = %q, %v", got, err)
	}
	if gotPath != "/v1/responses" || gotModel != "gpt-6.3-astra" || gotInstructions != "只输出歌词" {
		t.Fatalf("path=%q model=%q instructions=%q", gotPath, gotModel, gotInstructions)
	}
	if gotText != "歌名：晴天 艺人：周杰伦 时长：3:00" {
		t.Fatalf("text = %q", gotText)
	}
	const prefix = "data:audio/mp4;base64,"
	if !strings.HasPrefix(gotAudioURL, prefix) {
		t.Fatalf("audio_url = %q", gotAudioURL)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotAudioURL, prefix))
	if err != nil || string(decoded) != "fake-encoded-.m4a" {
		t.Fatalf("audio bytes = %q, %v", decoded, err)
	}
	pub, err = r.svc.PublicSettings(ctx)
	if err != nil || pub.Usage.Requests != 1 || pub.Usage.PromptTokens != 200 ||
		pub.Usage.CompletionTokens != 50 || pub.Usage.TotalTokens != 250 {
		t.Fatalf("usage = %+v, %v", pub.Usage, err)
	}
}

func TestGenerateIncludesReferenceLyric(t *testing.T) {
	ctx := context.Background()
	const reference = "[00:01.00]旧歌词参考\n[00:02.00]第二句"
	for _, tc := range []struct {
		name     string
		protocol string
	}{
		{name: "chat", protocol: ProtocolChat},
		{name: "responses", protocol: ProtocolResponses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "song.mp3", audioInfo{CodecName: "mp3", SampleRate: 44100, Channels: 2, BitRate: 128000, Duration: 120})
			var gotSystem, gotText string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var body struct {
					Instructions string `json:"instructions"`
					Messages     []struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
					} `json:"messages"`
					Input []struct {
						Role    string `json:"role"`
						Content []struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					} `json:"input"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
					http.Error(w, "bad request", http.StatusBadRequest)
					return
				}
				if tc.protocol == ProtocolResponses {
					gotSystem = body.Instructions
					if len(body.Input) > 0 && len(body.Input[0].Content) > 0 {
						gotText = body.Input[0].Content[0].Text
					}
					_, _ = w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"[00:01.00]新歌词"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`))
					return
				}
				if len(body.Messages) > 0 {
					_ = json.Unmarshal(body.Messages[0].Content, &gotSystem)
				}
				if len(body.Messages) > 1 {
					var parts []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					}
					if err := json.Unmarshal(body.Messages[1].Content, &parts); err == nil && len(parts) > 0 {
						gotText = parts[0].Text
					}
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"[00:01.00]新歌词"}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
			}))
			defer server.Close()
			if err := r.svc.SaveWithProtocol(ctx, true, server.URL+"/v1", "audio-model", "sk-test-key", "只输出歌词", false, tc.protocol); err != nil {
				t.Fatal(err)
			}
			got, err := r.svc.GenerateWithReference(ctx, r.sourcePath, "晴天", "周杰伦", reference)
			if err != nil || got != "[00:01.00]新歌词" {
				t.Fatalf("generate = %q, %v", got, err)
			}
			if !strings.Contains(gotSystem, "只输出歌词") || !strings.Contains(gotSystem, "不能照搬时间轴") ||
				!strings.Contains(gotSystem, "沿用原歌词的整句分行") {
				t.Fatalf("system prompt = %q", gotSystem)
			}
			if !strings.Contains(gotText, "歌名：晴天 艺人：周杰伦 时长：2:00") ||
				!strings.Contains(gotText, reference) ||
				!strings.Contains(gotText, "仅供参考") {
				t.Fatalf("user text = %q", gotText)
			}
		})
	}
}
