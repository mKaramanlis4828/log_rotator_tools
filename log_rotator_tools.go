package log_rotator_tools

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Rotator rotates a single log file once it exceeds MaxSize bytes.
//
// The rotation scheme is deliberately simple: the active file is renamed to
// "<name>.1", any existing "<name>.1" becomes "<name>.2", and so on, up to
// MaxBackups. A backup beyond MaxBackups is removed. This keeps the most
// recent history close at hand (small suffix) without requiring a manifest
// or timestamps in the filename.
//
// A Rotator is safe for concurrent use: every mutating operation is guarded
// by an internal mutex. The zero value is not usable; construct one with
// NewRotator.
type Rotator struct {
	mu         sync.Mutex
	path       string
	maxSize    int64
	maxBackups int
}

// NewRotator returns a Rotator that manages the file at path.
//
// maxSize is the maximum size in bytes the active file may reach before the
// next Write rotates it. A non-positive maxSize disables size-based rotation
// entirely (the file grows without bound).
//
// maxBackups is the number of rotated files to keep. A negative value is
// treated as zero: the active file is truncated instead of being preserved.
func NewRotator(path string, maxSize int64, maxBackups int) *Rotator {
	if maxBackups < 0 {
		maxBackups = 0
	}
	return &Rotator{
		path:       path,
		maxSize:    maxSize,
		maxBackups: maxBackups,
	}
}

// Path returns the path of the active log file.
func (r *Rotator) Path() string {
	return r.path
}

// Write appends p to the active log file, rotating first if the write would
// push the file past MaxSize. It returns the number of bytes written and any
// error encountered.
//
// The rotation check uses the size of the file on disk, not an in-memory
// counter, so external writers that append to the same file are accounted
// for. The trade-off is a stat call on every Write; for a log rotator that
// is acceptable and avoids drifting out of sync with reality.
func (r *Rotator) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.maxSize > 0 {
		info, err := os.Stat(r.path)
		if err == nil && info.Size()+int64(len(p)) > r.maxSize {
			if err := r.rotate(); err != nil {
				return 0, err
			}
		} else if err != nil && !os.IsNotExist(err) {
			return 0, err
		}
	}

	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	n, err := f.Write(p)
	if err != nil {
		return n, err
	}
	return n, nil
}

// Rotate forces a rotation regardless of the current file size. It is useful
// for log-rotation-on-signal handlers. Rotate on a missing file is a no-op.
func (r *Rotator) Rotate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rotate()
}

// rotate performs the rename cascade. The caller must hold r.mu.
func (r *Rotator) rotate() error {
	if r.maxBackups == 0 {
		// No history is wanted: drop the contents but keep the file so
		// that any process holding an open descriptor keeps writing to
		// the same inode.
		return os.Truncate(r.path, 0)
	}

	// Remove the oldest backup that would be pushed out of range.
	oldest := r.backupPath(r.maxBackups)
	if _, err := os.Stat(oldest); err == nil {
		if err := os.Remove(oldest); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	// Shift every existing backup up by one, from highest to lowest so
	// that we never overwrite a file we still need to move.
	for i := r.maxBackups - 1; i >= 1; i-- {
		from := r.backupPath(i)
		to := r.backupPath(i + 1)
		if _, err := os.Stat(from); err == nil {
			if err := os.Rename(from, to); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	// Finally move the active file to ".1". If it does not exist there is
	// nothing to rotate; leave the directory untouched.
	if _, err := os.Stat(r.path); err == nil {
		return os.Rename(r.path, r.backupPath(1))
	} else if os.IsNotExist(err) {
		return nil
	} else {
		return err
	}
}

// backupPath returns the path for the backup with the given suffix.
func (r *Rotator) backupPath(n int) string {
	return r.path + "." + strconv.Itoa(n)
}

// ListBackups returns the paths of the currently existing backups, ordered
// from newest (suffix 1) to oldest. Missing suffixes are skipped, so the
// slice length tells you how many backups exist right now.
func (r *Rotator) ListBackups() ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var paths []string
	for i := 1; i <= r.maxBackups; i++ {
		p := r.backupPath(i)
		if _, err := os.Stat(p); err == nil {
			paths = append(paths, p)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return paths, nil
}

// ParseBackupIndex extracts the numeric suffix from a backup filename that
// belongs to the active file at path. It returns the suffix and true when
// name is a backup of path, and 0,false otherwise.
//
// This is exported because callers that scan a directory for backups need a
// single source of truth for the naming scheme; duplicating the ".N" rule
// elsewhere is how backup scanners drift out of sync with the rotator.
func ParseBackupIndex(path, name string) (int, bool) {
	prefix := filepath.Base(path) + "."
	if !strings.HasPrefix(name, prefix) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(name, prefix))
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// SortBackups orders backup filenames from newest (lowest index) to oldest.
// Filenames that do not match the backup pattern are placed after all valid
// backups, sorted lexically, so callers can still surface unexpected files.
func SortBackups(path string, names []string) {
	sort.SliceStable(names, func(i, j int) bool {
		iIdx, iOK := ParseBackupIndex(path, names[i])
		jIdx, jOK := ParseBackupIndex(path, names[j])
		switch {
		case iOK && jOK:
			return iIdx < jIdx
		case iOK:
			return true
		case jOK:
			return false
		default:
			return names[i] < names[j]
		}
	})
}

// String describes the rotator in a form suitable for logs. It never touches
// the filesystem, so it is safe to call while another goroutine is rotating.
func (r *Rotator) String() string {
	return fmt.Sprintf("Rotator{path=%q maxSize=%d maxBackups=%d}", r.path, r.maxSize, r.maxBackups)
}
