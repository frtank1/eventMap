// Package logger sets up structured logs (slog): JSON in production, text in dev.
package logger

import (
	"log/slog"
	"os"
)

func New(appEnv string) *slog.Logger {
	var h slog.Handler
	if appEnv == "prod" {
		h = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	} else {
		h = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug})
	}
	l := slog.New(h).With("service", "eventmap")
	slog.SetDefault(l)
	return l
}
