package store

import (
	"context"
	"testing"
)

func TestAIUsage(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	for _, row := range []struct {
		day                       string
		prompt, completion, total int64
	}{
		{"2026-12-12", 10, 20, 30},
		{"2026-12-12", 1, 2, 3},
		{"2026-12-11", 5, 5, 10},
	} {
		if err := st.AddAIUsage(ctx, row.day, row.prompt, row.completion, row.total); err != nil {
			t.Fatalf("add usage: %v", err)
		}
	}

	total, today, err := st.AIUsage(ctx, "2026-12-12")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if total.Requests != 3 || total.PromptTokens != 16 || total.CompletionTokens != 27 || total.TotalTokens != 43 {
		t.Fatalf("total = %+v", total)
	}
	if today.Requests != 2 || today.PromptTokens != 11 || today.CompletionTokens != 22 || today.TotalTokens != 33 {
		t.Fatalf("today = %+v", today)
	}
}
