package logging

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const activeName = "postela.log"

// rotationWriter owns the active log file and serializes writes, rotation
// and close. A JSON record is written as a single unit. An individual record
// larger than maxSize is kept intact in its own file.
type rotationWriter struct {
	mu        sync.Mutex
	directory string
	maxSize   int64
	maxFiles  int64
	file      *os.File
	size      int64
	closed    bool
	fallback  *slog.Logger
}

func (w *rotationWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	n, err := w.write(p)
	if err != nil && w.fallback != nil {
		w.fallback.Error("log file write failed", "subsystem", "logging", "operation", "write", "error", err.Error())
	}
	return n, err
}

func (w *rotationWriter) write(p []byte) (int, error) {
	if w.closed {
		return 0, os.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	// Subtraction avoids overflowing the size calculation.
	if w.size > 0 && int64(len(p)) > w.maxSize-w.size {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

func (w *rotationWriter) path(index int64) string {
	name := activeName
	if index > 0 {
		name += "." + strconv.FormatInt(index, 10)
	}
	return filepath.Join(w.directory, name)
}

func (w *rotationWriter) open() error {
	file, err := os.OpenFile(w.path(0), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return err
	}
	w.file = file
	w.size = info.Size()
	return nil
}

// archives returns only files owned by this rotation scheme, newest index
// first. Other files in the configured directory are not affected.
func (w *rotationWriter) archives() ([]int64, error) {
	entries, err := os.ReadDir(w.directory)
	if err != nil {
		return nil, err
	}
	var indices []int64
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), activeName+".")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		index, err := strconv.ParseInt(suffix, 10, 64)
		if err == nil && index > 0 && strconv.FormatInt(index, 10) == suffix {
			indices = append(indices, index)
		}
	}
	sort.Slice(indices, func(i, j int) bool { return indices[i] < indices[j] })
	return indices, nil
}

func (w *rotationWriter) prune() error {
	indices, err := w.archives()
	if err != nil {
		return err
	}
	for _, index := range indices {
		if index >= w.maxFiles {
			if err := os.Remove(w.path(index)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func (w *rotationWriter) rotate() error {
	indices, err := w.archives()
	if err != nil {
		return err
	}
	// Leave room for the previous active file. Iterate backwards so that
	// each rename has a free destination.
	for i := len(indices) - 1; i >= 0; i-- {
		index := indices[i]
		if index >= w.maxFiles-1 {
			if err := os.Remove(w.path(index)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		} else if err := os.Rename(w.path(index), w.path(index+1)); err != nil {
			return err
		}
	}

	file := w.file
	w.file = nil
	if err := file.Close(); err != nil {
		return err
	}
	if w.maxFiles == 1 {
		if err := os.Remove(w.path(0)); err != nil {
			return err
		}
	} else if err := os.Rename(w.path(0), w.path(1)); err != nil {
		return err
	}
	return w.open()
}

func (w *rotationWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
