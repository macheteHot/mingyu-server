package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// BatchItem is one row of a cleanup batch.
type BatchItem struct {
	ID            string `json:"id"`
	Source        string `json:"source"`
	Title         string `json:"title"`
	Artist        string `json:"artist,omitempty"`
	OriginalTitle string `json:"originalTitle,omitempty"`
	Uploader      string `json:"uploader,omitempty"`
	Description   string `json:"description,omitempty"`
	Duration      int    `json:"duration,omitempty"`
}

// BatchResult is the model's answer for one row.
type BatchResult struct {
	ID     string `json:"id"`
	Artist string `json:"artist"`
	Title  string `json:"title"`
	Album  string `json:"album"`
	Year   int    `json:"year"`
}

// CleanBatch cleans many rows in one call. Callers must validate the returned
// ids against their own input; unknown ids are the model misbehaving.
func (s *Service) CleanBatch(ctx context.Context, items []BatchItem) ([]BatchResult, error) {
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

	payload, _ := json.Marshal(items)
	body := map[string]any{
		"model":       cfg.Model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": batchPrompt},
			{"role": "user", "content": string(payload)},
		},
		"response_format": map[string]string{"type": "json_object"},
	}

	content, err := s.chat(ctx, cfg, body)
	if err != nil {
		return nil, err
	}
	var out struct {
		Items []BatchResult `json:"items"`
	}
	if err := json.Unmarshal([]byte(stripFences(content)), &out); err != nil {
		return nil, fmt.Errorf("模型返回的不是 JSON: %w", err)
	}
	return out.Items, nil
}
