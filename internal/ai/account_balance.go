package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// providerBalance queries the configured endpoint for the account balance. Only
// DeepSeek-compatible /user/balance and OpenRouter /key are known; other APIs
// report that they cannot be queried rather than guessing.
func (s *Service) providerBalance(ctx context.Context, cfg Settings) Balance {
	origin := originURL(cfg.BaseURL)
	if origin == "" {
		return Balance{Error: "接口地址无效"}
	}
	if balance, supported, err := s.deepseekBalance(ctx, origin+"/user/balance", cfg.APIKey); err != nil {
		return Balance{Error: err.Error()}
	} else if supported {
		return balance
	}
	if strings.Contains(strings.ToLower(cfg.BaseURL), "openrouter.ai") {
		return s.openRouterBalance(ctx, cfg)
	}
	return Balance{Error: "该接口不支持余额查询"}
}

func (s *Service) deepseekBalance(ctx context.Context, endpoint, key string) (Balance, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Balance{}, false, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := s.client.Do(req)
	if err != nil {
		return Balance{}, false, fmt.Errorf("查询余额失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return Balance{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return Balance{}, false, fmt.Errorf("余额接口 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Balance{}, false, err
	}
	var out struct {
		IsAvailable bool `json:"is_available"`
		Infos       []struct {
			Currency string `json:"currency"`
			Total    string `json:"total_balance"`
			Granted  string `json:"granted_balance"`
			ToppedUp string `json:"topped_up_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Balance{}, false, errors.New("余额接口返回了意外的内容")
	}
	if len(out.Infos) == 0 {
		return Balance{}, false, nil
	}
	info := out.Infos[0]
	return Balance{
		Supported: true,
		Available: out.IsAvailable,
		Currency:  info.Currency,
		Total:     info.Total,
		Granted:   info.Granted,
		ToppedUp:  info.ToppedUp,
	}, true, nil
}

func (s *Service) openRouterBalance(ctx context.Context, cfg Settings) Balance {
	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/key"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Balance{Error: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	resp, err := s.client.Do(req)
	if err != nil {
		return Balance{Error: "查询余额失败: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Balance{Error: fmt.Sprintf("余额接口 HTTP %d", resp.StatusCode)}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Balance{Error: err.Error()}
	}
	var out struct {
		Data struct {
			Usage          float64  `json:"usage"`
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Balance{Error: "余额接口返回了意外的内容"}
	}
	balance := Balance{
		Supported: true,
		Available: true,
		Currency:  "USD",
		Spent:     strconv.FormatFloat(out.Data.Usage, 'f', 2, 64),
	}
	if out.Data.Limit != nil {
		balance.Limit = strconv.FormatFloat(*out.Data.Limit, 'f', 2, 64)
	}
	if out.Data.LimitRemaining != nil {
		balance.Total = strconv.FormatFloat(*out.Data.LimitRemaining, 'f', 2, 64)
		balance.Available = *out.Data.LimitRemaining > 0
	}
	return balance
}

func originURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
