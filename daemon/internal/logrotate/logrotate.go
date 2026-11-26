// Package logrotate provides a size-based rotating append writer.
//
// Boundaries:
//   - Handles only rotation and retention of the current file plus N backups; no compression, no scheduled jobs.
//   - A failed rotation never loses writes: keep writing to the current file rather than let a failed rename make the log/ledger unwritable.
//   - Writes on a single Writer are serialized, so rotation and writes never interleave across two files.
package logrotate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// Default retention balances local diagnostics against disk usage.
const (
	DefaultMaxSize    int64 = 20 << 20 // 20 MiB
	DefaultMaxBackups       = 5
)

// Writer is a size-based rotating append writer (concurrency-safe).
type Writer struct {
	path       string
	maxSize    int64
	maxBackups int

	mu   sync.Mutex
	file *os.File
	size int64
}

// New opens or creates the writer for path. maxSize<=0 uses the default; maxBackups<0 keeps no backups.
func New(path string, maxSize int64, maxBackups int) (*Writer, error) {
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}
	if maxBackups < 0 {
		maxBackups = 0
	}
	w := &Writer{path: path, maxSize: maxSize, maxBackups: maxBackups}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	return w, nil
}

// Write appends data. The returned count reflects bytes actually written; rotation only changes the destination file, not the return value.
func (w *Writer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.maxSize {
		// A failed rotation does not affect this write: keep writing to the current file.
		_ = w.rotateLocked()
	}
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	if err != nil {
		return n, fmt.Errorf("write %s: %w", w.path, err)
	}
	return n, nil
}

// Sync flushes the current file to disk; every ledger record must be persisted.
func (w *Writer) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	if err := w.file.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", w.path, err)
	}
	return nil
}

// Close closes the current file; a later write reopens it without rotating.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closeLocked()
}

func (w *Writer) openLocked() error {
	if err := os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", w.path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("stat %s: %w", w.path, err)
	}
	w.file = file
	w.size = info.Size()
	return nil
}

func (w *Writer) closeLocked() error {
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	if err != nil && !errors.Is(err, os.ErrClosed) {
		return err
	}
	return nil
}

// rotateLocked renames the current file to .1 and shifts backups up by one.
func (w *Writer) rotateLocked() error {
	if err := w.closeLocked(); err != nil {
		return err
	}
	if w.maxBackups <= 0 {
		if err := os.Remove(w.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = w.openLocked()
			return err
		}
		return w.openLocked()
	}
	// Drop the oldest backup, shift the rest up, then move the current file to .1.
	oldest := w.path + "." + strconv.Itoa(w.maxBackups)
	if err := os.Remove(oldest); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = w.openLocked()
		return err
	}
	for index := w.maxBackups - 1; index >= 1; index-- {
		from := w.path + "." + strconv.Itoa(index)
		to := w.path + "." + strconv.Itoa(index+1)
		if err := os.Rename(from, to); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = w.openLocked()
			return err
		}
	}
	if err := os.Rename(w.path, w.path+".1"); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = w.openLocked()
		return err
	}
	w.size = 0
	return w.openLocked()
}
