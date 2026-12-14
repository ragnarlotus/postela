package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const defaultConfigPath = "../../config.default.toml"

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
	if code := run(defaultConfigPath, path, &stderr); code != 0 {
		t.Fatalf("expected success, exit=%d, stderr=%s", code, stderr.String())
	}
	log := readLog(t, dir)
	if !containsLog(t, log, "WARN", "unknown configuration key ignored") || !strings.Contains(log, "obsolete.password") {
		t.Fatal("unknown configuration key was not reported")
	}
	if !containsLog(t, log, "INFO", "initial configuration and logging initialized") {
		t.Fatal("missing initialization log")
	}
	if strings.Contains(log, "test-secret-not-for-logging") || stderr.Len() != 0 {
		t.Fatal("unexpected configuration value or stderr output")
	}
}

func TestRunHonorsLoggingLevel(t *testing.T) {
	dir := t.TempDir()
	path := writeOverrides(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\n[logging]\nlevel = \"ERROR\"\ndirectory = "+strconv.Quote(dir)+"\n[obsolete]\nunused = true\n")
	var stderr bytes.Buffer
	if code := run(defaultConfigPath, path, &stderr); code != 0 {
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
	if code := run(defaultConfigPath, path, &stderr); code != 1 {
		t.Fatalf("expected startup failure, exit=%d", code)
	}
	log := readLog(t, dir)
	if !containsLog(t, log, "ERROR", "configuration validation failed") || !strings.Contains(log, "server.public_url") {
		t.Fatal("missing actionable validation error")
	}
	if containsLog(t, log, "INFO", "initial configuration and logging initialized") {
		t.Fatal("initialization was reported as successful")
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
	if code := run(defaultConfigPath, path, &stderr); code != 1 {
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
	if code := run(defaultConfigPath, path, &stderr); code != 1 {
		t.Fatalf("expected startup failure, exit=%d", code)
	}
	if !containsLog(t, stderr.String(), "ERROR", "logging initialization failed") || !strings.Contains(stderr.String(), "logging.level") {
		t.Fatal("missing logging initialization diagnostic")
	}
}
