package logging

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func readRecords(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var records []map[string]any
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var record map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatalf("invalid JSON log record: %v", err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

func TestJSONLevelsAndAttributes(t *testing.T) {
	levels := []string{"DEBUG", "INFO", "WARN", "ERROR"}
	for i, level := range levels {
		t.Run(level, func(t *testing.T) {
			dir := t.TempDir()
			logger, closer, err := New(level, dir, 1024*1024, 5)
			if err != nil {
				t.Fatal(err)
			}
			logger = logger.With("subsystem", "test")
			logger.Debug("debug")
			logger.Info("info")
			logger.Warn("warn")
			logger.Error("error", "operation", "test")
			if err := closer.Close(); err != nil {
				t.Fatal(err)
			}
			records := readRecords(t, filepath.Join(dir, activeName))
			if len(records) != len(levels)-i {
				t.Fatalf("expected %d records, got %d", len(levels)-i, len(records))
			}
			for j, record := range records {
				if record["level"] != levels[i+j] || record["subsystem"] != "test" || record["time"] == nil {
					t.Fatalf("unexpected record: %v", record)
				}
			}
			if records[len(records)-1]["operation"] != "test" {
				t.Fatal("structured attribute missing")
			}
		})
	}
}

func newTestWriter(t *testing.T, directory string, size, count int64) *rotationWriter {
	t.Helper()
	w := &rotationWriter{directory: directory, maxSize: size, maxFiles: count}
	if err := w.prune(); err != nil {
		t.Fatal(err)
	}
	if err := w.open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	return w
}

func writeRecord(t *testing.T, w *rotationWriter, record string) {
	t.Helper()
	if n, err := w.Write([]byte(record)); err != nil || n != len(record) {
		t.Fatalf("write: %d, %v", n, err)
	}
}

func assertFile(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != expected {
		t.Fatalf("%s: expected %q, got %q", path, expected, string(data))
	}
}

func TestRotationRetentionAndRestart(t *testing.T) {
	dir := t.TempDir()
	w := newTestWriter(t, dir, 6, 3)
	for _, record := range []string{"aa\n", "bb\n", "cc\n", "dd\n", "ee\n", "ff\n", "gg\n"} {
		writeRecord(t, w, record)
	}
	assertFile(t, w.path(0), "gg\n")
	assertFile(t, w.path(1), "ee\nff\n")
	assertFile(t, w.path(2), "cc\ndd\n")
	if _, err := os.Stat(w.path(3)); !os.IsNotExist(err) {
		t.Fatalf("unexpected extra archive: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated.log"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	restarted := newTestWriter(t, dir, 6, 2)
	if _, err := os.Stat(restarted.path(2)); !os.IsNotExist(err) {
		t.Fatalf("obsolete archive not removed: %v", err)
	}
	writeRecord(t, restarted, "hh\n")
	assertFile(t, restarted.path(0), "gg\nhh\n")
	writeRecord(t, restarted, "ii\n")
	assertFile(t, restarted.path(0), "ii\n")
	assertFile(t, restarted.path(1), "gg\nhh\n")
	assertFile(t, filepath.Join(dir, "unrelated.log"), "keep")
}

func TestSingleFileAndOversizeRecord(t *testing.T) {
	w := newTestWriter(t, t.TempDir(), 4, 1)
	writeRecord(t, w, "abc\n")
	writeRecord(t, w, "oversize\n")
	assertFile(t, w.path(0), "oversize\n")
	writeRecord(t, w, "x\n")
	assertFile(t, w.path(0), "x\n")
	if _, err := os.Stat(w.path(1)); !os.IsNotExist(err) {
		t.Fatalf("single-file retention created an archive: %v", err)
	}
}

func TestConcurrentLoggingWithRotation(t *testing.T) {
	dir := t.TempDir()
	logger, closer, err := New("INFO", dir, 512, 200)
	if err != nil {
		t.Fatal(err)
	}
	const workers, entries = 8, 25
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			log := logger.With("worker", worker)
			for i := 0; i < entries; i++ {
				log.Info("concurrent record", "id", fmt.Sprintf("%d:%d", worker, i))
			}
		}(worker)
	}
	wg.Wait()
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 2 {
		t.Fatal("test did not exercise rotation")
	}
	seen := make(map[string]bool)
	for _, file := range files {
		info, err := file.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > 512 {
			t.Fatalf("unexpected oversized file: %s", file.Name())
		}
		for _, record := range readRecords(t, filepath.Join(dir, file.Name())) {
			id, ok := record["id"].(string)
			if !ok || seen[id] {
				t.Fatalf("invalid or duplicate log record: %v", record)
			}
			seen[id] = true
		}
	}
	if len(seen) != workers*entries {
		t.Fatalf("expected %d distinct records, got %d", workers*entries, len(seen))
	}
}

func TestNewRejectsInvalidSettings(t *testing.T) {
	for _, tc := range []struct {
		level string
		size  int64
		count int64
	}{
		{"TRACE", 100, 2}, {"INFO", 0, 2}, {"INFO", 100, 0},
	} {
		if _, closer, err := New(tc.level, t.TempDir(), tc.size, tc.count); err == nil {
			_ = closer.Close()
			t.Fatal("invalid logging settings accepted")
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, closer, err := New("INFO", path, 100, 2); err == nil {
		_ = closer.Close()
		t.Fatal("expected directory initialization failure")
	}
}

func TestWriteAfterClose(t *testing.T) {
	w := newTestWriter(t, t.TempDir(), 100, 2)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if n, err := w.Write([]byte("record")); n != 0 || err == nil {
		t.Fatalf("write after close: %d, %v", n, err)
	}
}

func TestWriteFailureDoesNotRepeatPayload(t *testing.T) {
	// Force a file-open failure after closing the active file descriptor.
	// Use a separate JSON fallback to inspect the diagnostic.
	dir := t.TempDir()
	w := newTestWriter(t, dir, 100, 2)
	var fallback strings.Builder
	w.fallback = slog.New(slog.NewJSONHandler(&fallback, nil))
	if err := w.file.Close(); err != nil {
		t.Fatal(err)
	}
	w.file = nil
	if err := os.Remove(w.path(0)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(w.path(0), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("original log record")); err == nil {
		t.Fatal("expected write error")
	}
	if strings.Contains(fallback.String(), "original log record") || !strings.Contains(fallback.String(), "log file write failed") {
		t.Fatalf("unexpected failure diagnostic: %s", fallback.String())
	}
}
