package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
)

// New creates a JSON logger and its file sink. Close the returned sink
// after all application goroutines have stopped logging.
//
// Callers must supply only safe messages and structured attributes: passwords,
// session tokens, message bodies and other authentication secrets must never
// be passed to the logger, including at DEBUG level (RTCA037).
func New(level, directory string, maxFileSize, maxFiles int64) (*slog.Logger, io.Closer, error) {
	var minimum slog.Level
	switch level {
	case "DEBUG":
		minimum = slog.LevelDebug
	case "INFO":
		minimum = slog.LevelInfo
	case "WARN":
		minimum = slog.LevelWarn
	case "ERROR":
		minimum = slog.LevelError
	default:
		return nil, nil, fmt.Errorf("logging.level: must be DEBUG, INFO, WARN or ERROR")
	}
	if directory == "" || maxFileSize <= 0 || maxFiles <= 0 {
		return nil, nil, fmt.Errorf("logging: directory and positive rotation limits are required")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, nil, fmt.Errorf("create log directory: %w", err)
	}

	sink := &rotationWriter{
		directory: directory,
		maxSize:   maxFileSize,
		maxFiles:  maxFiles,
		// slog's convenience logging methods do not propagate handler errors.
		// Report sink failures independently, without repeating the log payload.
		fallback: slog.New(slog.NewJSONHandler(os.Stderr, nil)),
	}
	if err := sink.prune(); err != nil {
		return nil, nil, fmt.Errorf("initialize log retention: %w", err)
	}
	if err := sink.open(); err != nil {
		return nil, nil, fmt.Errorf("open log file: %w", err)
	}
	return slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: minimum})), sink, nil
}
