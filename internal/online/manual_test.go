package online

import (
	"testing"

	"github.com/macheteHot/mingyu-server/internal/ai"
)

func TestApplyCleanHints(t *testing.T) {
	model := ai.BatchResult{ID: "so-1", Title: "Model Title", Artist: "Model Artist", Album: "Model Album", Year: 1999}
	got := applyCleanHints(model, CleanHints{Title: "  Provided Title  ", Artist: "Provided Artist", Year: 2024})
	if got.ID != "so-1" || got.Title != "Provided Title" || got.Artist != "Provided Artist" ||
		got.Album != "Model Album" || got.Year != 2024 {
		t.Fatalf("applyCleanHints = %+v", got)
	}
	// Empty hints leave model output untouched.
	if again := applyCleanHints(model, CleanHints{}); again != model {
		t.Fatalf("empty hints changed result: %+v", again)
	}
	got = applyCleanHints(model, CleanHints{Album: "Provided Album"})
	if got.Title != "Model Title" || got.Album != "Provided Album" || got.Year != 1999 {
		t.Fatalf("partial hints = %+v", got)
	}
}
