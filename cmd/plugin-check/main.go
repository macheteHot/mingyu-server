// Command plugin-check is a protocol consistency checker for Mingyu Server
// plugins. It runs manifest, health, init/config_schema and capability checks
// the same way the core does and reports actionable problems.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/plugincheck"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func main() {
	fs := flag.NewFlagSet("plugin-check", flag.ExitOnError)
	var (
		token   = fs.String("token", os.Getenv("PLUGIN_TOKEN"), "插件 token（默认读取 PLUGIN_TOKEN 环境变量）")
		config  = fs.String("config", "", "config_schema 配置 JSON 字符串或 @文件路径")
		sets    stringList
		query   = fs.String("query", "test", "source.search 查询词")
		trackID = fs.String("track-id", "", "用于 source.meta/stream/thumbnail/lyrics 的样例曲目 ID")
		link    = fs.String("link", "", "用于 source.resolve/meta 路由的样例页面 URL")
		title   = fs.String("title", "", "lyrics.search / metadata.search / lyrics.generate 样例歌名")
		artist  = fs.String("artist", "", "lyrics.search / metadata.search / artist.avatar 样例歌手名")
		album   = fs.String("album", "", "lyrics.search / metadata.search 样例专辑名")
		dur     = fs.Int("duration", 0, "lyrics.search / metadata.search 样例时长（秒）")
		aliases = fs.String("aliases", "", "artist.avatar 别名，逗号分隔")
		audio   = fs.String("audio", "", "lyrics.generate 样例音频文件路径")
		limit   = fs.Int("limit", 5, "搜索类请求的 limit")
		timeout = fs.Duration("timeout", 0, "覆盖单次请求超时（默认按能力：15s/10s，歌词生成 10m）")
		asJSON  = fs.Bool("json", false, "输出 JSON 报告")
		strict  = fs.Bool("strict", false, "把 warning 也视为失败（退出码 1）")
	)
	fs.Var(&sets, "set", "设置一个配置字段 key=value（可重复；value 按 JSON 标量解析，否则按字符串）")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "用法：")
		fmt.Fprintln(out, "  plugin-check [options] <插件基础地址>")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "示例：")
		fmt.Fprintln(out, `  plugin-check -token "$PLUGIN_TOKEN" http://127.0.0.1:9100`)
		fmt.Fprintln(out, `  plugin-check -token tok -config '{"cookie":"..."}' http://127.0.0.1:9100`)
		fmt.Fprintln(out, `  plugin-check -set cookie=abc -set concurrency=2 http://127.0.0.1:9100`)
		fmt.Fprintln(out, `  plugin-check -token tok -link 'https://example.com/watch?v=1' -query '夜曲' http://127.0.0.1:9100`)
		fmt.Fprintln(out)
		fmt.Fprintln(out, "选项：")
		fs.PrintDefaults()
	}
	_ = fs.Parse(os.Args[1:])

	baseURL := strings.TrimSpace(os.Getenv("MINGYU_PLUGIN_URL"))
	if fs.NArg() > 0 {
		baseURL = strings.TrimSpace(fs.Arg(0))
	}
	if baseURL == "" {
		fs.Usage()
		os.Exit(2)
	}

	cfg, err := parseConfig(*config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "解析 -config 失败：", err)
		os.Exit(2)
	}
	for _, item := range sets {
		key, raw, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(key) == "" {
			fmt.Fprintf(os.Stderr, "无效的 -set %q，格式应为 key=value\n", item)
			os.Exit(2)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		cfg[strings.TrimSpace(key)] = parseScalar(raw)
	}
	var aliasList []string
	for _, a := range strings.Split(*aliases, ",") {
		if a = strings.TrimSpace(a); a != "" {
			aliasList = append(aliasList, a)
		}
	}

	opts := plugincheck.Options{
		BaseURL:   baseURL,
		Token:     strings.TrimSpace(*token),
		Config:    cfg,
		Query:     strings.TrimSpace(*query),
		TrackID:   strings.TrimSpace(*trackID),
		Link:      strings.TrimSpace(*link),
		Title:     strings.TrimSpace(*title),
		Artist:    strings.TrimSpace(*artist),
		Album:     strings.TrimSpace(*album),
		Duration:  *dur,
		Aliases:   aliasList,
		AudioPath: strings.TrimSpace(*audio),
		Limit:     *limit,
		Timeout:   *timeout,
	}
	report := plugincheck.Run(context.Background(), opts)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else {
		fmt.Print(report.String())
	}
	if report.Summary.Fail > 0 || (*strict && report.Summary.Warn > 0) {
		os.Exit(1)
	}
}

func parseConfig(raw string) (map[string]any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if strings.HasPrefix(raw, "@") {
		data, err := os.ReadFile(strings.TrimPrefix(raw, "@"))
		if err != nil {
			return nil, err
		}
		raw = strings.TrimSpace(string(data))
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func parseScalar(raw string) any {
	raw = strings.TrimSpace(raw)
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err == nil {
		switch v.(type) {
		case string, float64, bool:
			return v
		}
	}
	return raw
}
