package online

import (
	"io"
	"log/slog"

	"github.com/macheteHot/mingyu-server/internal/config"
)

func configForTest() config.External { return config.External{} }

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
