package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// ListModels uses the same OpenAI-compatible base URL as chat. Only IDs are
// exposed to the browser; upstream error bodies may contain credentials.
func (s *Service) ListModels(ctx context.Context, cfg Settings) ([]string, error) {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("请填写有效的 HTTP 或 HTTPS 接口地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.JoinPath("models").String(), nil)
	if err != nil {
		return nil, errors.New("接口地址无效")
	}
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接模型接口，请检查地址或网络")
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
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
