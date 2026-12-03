# log_rotator_tools

Rotates a log file by size, keeping a configurable number of old files as sequential backups (`app.log.1`, `app.log.2`, ...).

## Usage

```go
package main

import (
	"log"

	log_rotator_tools "log_rotator_tools"
)

func main() {
	r := log_rotator_tools.NewRotator("/var/log/app.log", 10*1024*1024, 5)
	if _, err := r.Write([]byte("first line\n")); err != nil {
		log.Fatal(err)
	}

	// Force a rotation on SIGHUP, for example.
	if err := r.Rotate(); err != nil {
		log.Fatal(err)
	}

	backups, err := r.ListBackups()
	if err != nil {
		log.Fatal(err)
	}
	log.Println(backups)
}
```

`Rotator` implements `io.Writer`, so it can be handed to `log.New` directly:

```go
logger := log.New(r, "", log.LstdFlags)
logger.Println("hello")
```

## Why this exists

Most log-rotation helpers either pull in a dependency or invent a timestamped naming scheme that makes "give me the last N rotations" awkward. This package keeps the scheme trivial: the active file is `path`, and backups are `path.1` (newest) through `path.N` (oldest). Deciding which file to delete is just an integer comparison, and a directory listing can be filtered with `ParseBackupIndex` and ordered with `SortBackups` without any extra state.

The trade-off is that the suffix is positional rather than temporal. If you want to correlate a backup with a wall-clock time you have to look at the file's mtime; the package deliberately does not embed timestamps in the name.

## Edge cases you will hit

- `maxBackups == 0` truncates the active file in place instead of renaming it. This keeps any process that already holds an open descriptor writing to the same inode, which is usually what you want for a live log.
- `maxSize <= 0` disables size-based rotation entirely. The file grows without bound; use `Rotate` if you still want manual rotation.
- The rotation decision is based on `os.Stat` of the file on disk, not an in-memory byte counter, so a second writer appending to the same file is accounted for. The cost is one stat per `Write`.
- `ListBackups` skips gaps: if only `.1` and `.3` exist, it returns those two paths and nothing for `.2`.

## API

- `NewRotator(path string, maxSize int64, maxBackups int) *Rotator`
- `(*Rotator) Write(p []byte) (int, error)`
- `(*Rotator) Rotate() error`
- `(*Rotator) ListBackups() ([]string, error)`
- `(*Rotator) Path() string`
- `(*Rotator) String() string`
- `ParseBackupIndex(path, name string) (int, bool)`
- `SortBackups(path string, names []string)`
