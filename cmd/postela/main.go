package main

import (
	"io"
	"log/slog"
	"os"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/logging"
)

func main() {
	os.Exit(run("config.default.toml", "config.toml", os.Stderr))
}

// run currently implements the initialization portion of the service lifecycle.
// It must not advertise readiness or accept connections until the remaining
// runtime resources and server have been implemented.
func run(defaultPath, overridePath string, stderr io.Writer) (exitCode int) {
	bootstrap := slog.New(slog.NewJSONHandler(stderr, nil))

	cfg, unknown, err := config.Load(defaultPath, overridePath)
	if err != nil {
		bootstrap.Error("configuration load failed", "subsystem", "config", "operation", "load", "error", err.Error())
		return 1
	}

	logger, closer, err := logging.New(cfg.Logging.Level, cfg.Logging.Directory, cfg.Logging.MaxFileSize, cfg.Logging.MaxFiles)
	if err != nil {
		bootstrap.Error("logging initialization failed", "subsystem", "logging", "operation", "initialize", "error", err.Error())
		return 1
	}
	defer func() {
		if err := closer.Close(); err != nil {
			bootstrap.Error("logging shutdown failed", "subsystem", "logging", "operation", "close", "error", err.Error())
			exitCode = 1
		}
	}()

	for _, key := range unknown {
		logger.Warn("unknown configuration key ignored", "subsystem", "config", "operation", "load", "key", key)
	}

	if err := cfg.Validate(); err != nil {
		logger.Error("configuration validation failed", "subsystem", "config", "operation", "validate", "error", err.Error())
		return 1
	}

	logger.Info("initial configuration and logging initialized", "subsystem", "startup", "operation", "initialize")
	return 0
}
