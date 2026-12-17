package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/logging"
	"github.com/ragnarlotus/postela/internal/resources"
	"github.com/ragnarlotus/postela/internal/storage"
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

	ctx := context.Background()
	logResourceSnapshot(logger, resources.Detect(ctx))
	configDir := filepath.Dir(defaultPath)
	db, err := storage.Open(ctx, configDir, cfg.Database.Path, cfg.Database.MaxConnections, cfg.Database.BusyTimeoutMS)
	if err != nil {
		logger.Error("database initialization failed", "subsystem", "storage", "operation", "initialize", "error", err.Error())
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			logger.Error("database shutdown failed", "subsystem", "storage", "operation", "close", "error", err.Error())
			exitCode = 1
		}
	}()

	backups, err := storage.NewBackups(db, configDir, cfg.Database.Backup.AutomaticDirectory, cfg.Database.Backup.PreMigrationDirectory, cfg.Database.Backup.MaxBackups)
	if err != nil {
		logger.Error("database backup initialization failed", "subsystem", "storage", "operation", "initialize", "error", err.Error())
		return 1
	}
	if err := storage.Migrate(ctx, backups, logger); err != nil {
		return 1
	}
	logger.Info("database initialized", "subsystem", "storage", "operation", "initialize")

	// The executable currently stops after resource initialization. Start
	// the scheduled-backup loop when the long-lived service is implemented.
	return 0
}

// logResourceSnapshot records observed ceilings, without treating missing
// limits as unlimited or selecting an automatic sizing policy.
func logResourceSnapshot(logger *slog.Logger, snapshot resources.Snapshot) {
	logger.Info("runtime resource ceilings detected",
		"subsystem", "resources", "operation", "detect",
		"memory_bytes", snapshot.MemoryBytes,
		"logical_cpus", snapshot.LogicalCPUs,
		"cpu_capacity", snapshot.CPUCapacity,
		"gomaxprocs", snapshot.GoMaxProcs,
		"open_files", snapshot.OpenFiles,
		"address_space_bytes", snapshot.AddressSpaceBytes,
	)
	for _, warning := range snapshot.Warnings {
		logger.Warn("runtime resource detection incomplete",
			"subsystem", "resources", "operation", "detect", "reason", warning)
	}
}
