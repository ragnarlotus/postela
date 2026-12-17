package main

import (
	"context"
	"bufio"
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ragnarlotus/postela/internal/resources"
	"github.com/ragnarlotus/postela/internal/storage"
)

const defaultConfigPath = "../../config.default.toml"

// Keep relative database and backup paths isolated from the repository.
func testDefaultConfig(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(defaultConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.default.toml")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeOverrides(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readLog(t *testing.T, directory string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, "postela.log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func containsLog(t *testing.T, data, level, message string) bool {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(data))
	found := false
	for scanner.Scan() {
		var record map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatalf("invalid JSON log: %v", err)
		}
		if record["level"] == level && record["msg"] == message {
			found = true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

func TestRunValidConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := writeOverrides(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\n[logging]\ndirectory = "+strconv.Quote(dir)+"\n[obsolete]\npassword = \"test-secret-not-for-logging\"\n")
	var stderr bytes.Buffer
	if code := run(testDefaultConfig(t), path, &stderr); code != 0 {
		t.Fatalf("expected success, exit=%d, stderr=%s", code, stderr.String())
	}
	log := readLog(t, dir)
	if !containsLog(t, log, "WARN", "unknown configuration key ignored") || !strings.Contains(log, "obsolete.password") {
		t.Fatal("unknown configuration key was not reported")
	}
	if !containsLog(t, log, "INFO", "initial configuration and logging initialized") {
		t.Fatal("missing initialization log")
	}
	if !containsLog(t, log, "INFO", "runtime resource ceilings detected") {
		t.Fatal("missing startup resource snapshot")
	}
	if strings.Contains(log, "test-secret-not-for-logging") || stderr.Len() != 0 {
		t.Fatal("unexpected configuration value or stderr output")
	}
}

func TestRunHonorsLoggingLevel(t *testing.T) {
	dir := t.TempDir()
	path := writeOverrides(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\n[logging]\nlevel = \"ERROR\"\ndirectory = "+strconv.Quote(dir)+"\n[obsolete]\nunused = true\n")
	var stderr bytes.Buffer
	if code := run(testDefaultConfig(t), path, &stderr); code != 0 {
		t.Fatalf("unexpected exit: %d", code)
	}
	if log := readLog(t, dir); log != "" {
		t.Fatalf("log below configured minimum: %s", log)
	}
}

func TestRunRejectsInvalidConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := writeOverrides(t, "[logging]\ndirectory = "+strconv.Quote(dir)+"\n")
	var stderr bytes.Buffer
	if code := run(testDefaultConfig(t), path, &stderr); code != 1 {
		t.Fatalf("expected startup failure, exit=%d", code)
	}
	log := readLog(t, dir)
	if !containsLog(t, log, "ERROR", "configuration validation failed") || !strings.Contains(log, "server.public_url") {
		t.Fatal("missing actionable validation error")
	}
	if containsLog(t, log, "INFO", "initial configuration and logging initialized") {
		t.Fatal("initialization was reported as successful")
	}
	if containsLog(t, log, "INFO", "runtime resource ceilings detected") {
		t.Fatal("resource detection ran before configuration validation")
	}
}

func TestRunReportsMissingDefaults(t *testing.T) {
	var stderr bytes.Buffer
	dir := t.TempDir()
	if code := run(filepath.Join(dir, "missing.toml"), filepath.Join(dir, "config.toml"), &stderr); code != 1 {
		t.Fatalf("expected startup failure, exit=%d", code)
	}
	if !containsLog(t, stderr.String(), "ERROR", "configuration load failed") || !strings.Contains(stderr.String(), "load default configuration") {
		t.Fatal("missing bootstrap diagnostic")
	}
}

func TestRunDoesNotLogInvalidTOMLValue(t *testing.T) {
	path := writeOverrides(t, "[obsolete]\npassword = 2026-99-99\n")
	var stderr bytes.Buffer
	if code := run(testDefaultConfig(t), path, &stderr); code != 1 {
		t.Fatalf("expected startup failure, exit=%d", code)
	}
	log := stderr.String()
	if !containsLog(t, log, "ERROR", "configuration load failed") || !strings.Contains(log, "line 2") || strings.Contains(log, "2026-99-99") {
		t.Fatalf("unexpected parser diagnostic: %s", log)
	}
}

func TestRunReportsLoggingInitializationFailure(t *testing.T) {
	path := writeOverrides(t, "[logging]\nlevel = \"INVALID\"\n")
	var stderr bytes.Buffer
	if code := run(testDefaultConfig(t), path, &stderr); code != 1 {
		t.Fatalf("expected startup failure, exit=%d", code)
	}
	if !containsLog(t, stderr.String(), "ERROR", "logging initialization failed") || !strings.Contains(stderr.String(), "logging.level") {
		t.Fatal("missing logging initialization diagnostic")
	}
}

func TestRunMigratesDatabaseAndPreservesItOnRestart(t *testing.T) {
	defaults := testDefaultConfig(t)
	configDir := filepath.Dir(defaults)
	logDir := t.TempDir()
	path := writeOverrides(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\n[logging]\ndirectory = "+strconv.Quote(logDir)+"\n")
	var stderr bytes.Buffer
	ctx := context.Background()
	if code := run(defaults, path, &stderr); code != 0 {
		t.Fatalf("startup failed: %d, stderr: %s", code, stderr.String())
	}
	db, err := storage.Open(ctx, configDir, "data/postela.sqlite", 4, 5000)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		db.Close()
		t.Fatalf("version=%d, err=%v", version, err)
	}
	if _, err := db.Exec("INSERT INTO accounts VALUES (1, 'user@example.com', 1000, 2000)"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if code := run(defaults, path, &stderr); code != 0 {
		t.Fatalf("second startup failed: %d, stderr: %s", code, stderr.String())
	}
	db, err = storage.Open(ctx, configDir, "data/postela.sqlite", 4, 5000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM accounts WHERE id = 1").Scan(&count); err != nil || count != 1 {
		t.Fatalf("stored account count=%d, err=%v", count, err)
	}
	entries, err := os.ReadDir(filepath.Join(configDir, "backups", "pre-migration"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected recovery files: %v, %v", entries, err)
	}
	log := readLog(t, logDir)
	if !containsLog(t, log, "INFO", "database initialized") || !containsLog(t, log, "INFO", "database migrations committed") {
		t.Fatal("missing database initialization diagnostics")
	}
}

func TestRunRejectsNewerDatabase(t *testing.T) {
	defaults := testDefaultConfig(t)
	configDir := filepath.Dir(defaults)
	logDir := t.TempDir()
	path := writeOverrides(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\n[logging]\ndirectory = "+strconv.Quote(logDir)+"\n")
	db, err := storage.Open(context.Background(), configDir, "data/postela.sqlite", 4, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 2"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := run(defaults, path, &stderr); code != 1 {
		t.Fatalf("expected incompatible schema failure, exit=%d", code)
	}
	log := readLog(t, logDir)
	if !containsLog(t, log, "ERROR", "database migration failed; startup must stop") || !strings.Contains(log, "unsupported database schema version") || containsLog(t, log, "INFO", "database initialized") {
		t.Fatalf("unexpected startup log: %s", log)
	}
}

func TestRunRejectsUnavailableMigrationBackupDirectory(t *testing.T) {
	defaults := testDefaultConfig(t)
	configDir := filepath.Dir(defaults)
	logDir := t.TempDir()
	blocked := filepath.Join(configDir, "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	path := writeOverrides(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\n[logging]\ndirectory = "+strconv.Quote(logDir)+"\n[database.backup]\npre_migration_directory = \"blocked\"\n")
	var stderr bytes.Buffer
	if code := run(defaults, path, &stderr); code != 1 {
		t.Fatalf("expected backup initialization failure, exit=%d", code)
	}
	log := readLog(t, logDir)
	if !containsLog(t, log, "ERROR", "database backup initialization failed") || containsLog(t, log, "INFO", "database initialized") {
		t.Fatalf("unexpected startup log: %s", log)
	}
	db, err := storage.Open(context.Background(), configDir, "data/postela.sqlite", 4, 5000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 0 {
		t.Fatalf("version=%d, err=%v", version, err)
	}
}

func TestLogResourceSnapshot(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	memory, files := uint64(536870912), uint64(1024)
	logResourceSnapshot(logger, resources.Snapshot{
		MemoryBytes: &memory, LogicalCPUs: 4, CPUCapacity: 1.5,
		GoMaxProcs: 2, OpenFiles: &files,
		Warnings: []string{"hidden ancestor limit"},
	})
	decoder := json.NewDecoder(&output)
	var info map[string]any
	if err := decoder.Decode(&info); err != nil { t.Fatal(err) }
	want := map[string]any{
		"level": "INFO", "msg": "runtime resource ceilings detected",
		"subsystem": "resources", "operation": "detect",
		"memory_bytes": float64(memory), "logical_cpus": float64(4),
		"cpu_capacity": 1.5, "gomaxprocs": float64(2),
		"open_files": float64(files), "address_space_bytes": nil,
	}
	for key, value := range want {
		if got, ok := info[key]; !ok || got != value {
			t.Fatalf("unexpected resource field %s: %v", key, got)
		}
	}
	var warning map[string]any
	if err := decoder.Decode(&warning); err != nil { t.Fatal(err) }
	if warning["level"] != "WARN" || warning["msg"] != "runtime resource detection incomplete" ||
		warning["reason"] != "hidden ancestor limit" {
		t.Fatalf("unexpected resource warning: %v", warning)
	}
}
