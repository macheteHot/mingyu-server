package store

import "context"

// AddLyricGenerationUsage records one successful audio-recognition call.
func (s *Store) AddLyricGenerationUsage(ctx context.Context, day string, prompt, completion, total int64) error {
	_, err := s.db.ExecContext(ctx,
		`insert into lyric_generation_usage (day, requests, prompt_tokens, completion_tokens, total_tokens)
		 values (?, 1, ?, ?, ?)
		 on conflict(day) do update set
		   requests = requests + 1,
		   prompt_tokens = prompt_tokens + excluded.prompt_tokens,
		   completion_tokens = completion_tokens + excluded.completion_tokens,
		   total_tokens = total_tokens + excluded.total_tokens`,
		day, prompt, completion, total)
	return err
}

// LyricGenerationUsage returns overall totals and the totals for day.
func (s *Store) LyricGenerationUsage(ctx context.Context, day string) (total, today AIUsageTotals, err error) {
	const columns = `coalesce(sum(requests), 0), coalesce(sum(prompt_tokens), 0),
		coalesce(sum(completion_tokens), 0), coalesce(sum(total_tokens), 0)`
	if err = s.db.QueryRowContext(ctx, `select `+columns+` from lyric_generation_usage`).
		Scan(&total.Requests, &total.PromptTokens, &total.CompletionTokens, &total.TotalTokens); err != nil {
		return AIUsageTotals{}, AIUsageTotals{}, err
	}
	if err = s.db.QueryRowContext(ctx, `select `+columns+` from lyric_generation_usage where day = ?`, day).
		Scan(&today.Requests, &today.PromptTokens, &today.CompletionTokens, &today.TotalTokens); err != nil {
		return AIUsageTotals{}, AIUsageTotals{}, err
	}
	return total, today, nil
}
