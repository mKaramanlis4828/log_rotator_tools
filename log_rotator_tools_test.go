package log_rotator_tools

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// newTestRotator creates a rotator in a fresh temp dir and returns it along
// with the directory so the caller can inspect files directly.
func newTestRotator(t *testing.T, maxSize int64, maxBackups int) (*Rotator, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	return NewRotator(path, maxSize, maxBackups), dir
}

func TestNewRotatorNegativeBackupsClamped(t *testing.T) {
	r := NewRotator("x.log", 100, -3)
	if r.maxBackups != 0 {
		t.Fatalf("maxBackups = %d, want 0", r.maxBackups)
	}
}

func TestWriteCreatesFile(t *testing.T) {
	r, _ := newTestRotator(t, 100, 2)
	n, err := r.Write([]byte("hello"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if n != 5 {
		t.Fatalf("n = %d, want 5", n)
	}
	data, err := os.ReadFile(r.Path())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("contents = %q, want %q", data, "hello")
	}
}

func TestWriteAppends(t *testing.T) {
	r, _ := newTestRotator(t, 1000, 2)
	if _, err := r.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("b")); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(r.Path())
	if string(data) != "ab" {
		t.Fatalf("contents = %q, want %q", data, "ab")
	}
}

func TestRotationBySize(t *testing.T) {
	// maxSize 10: writing 6 bytes twice triggers a rotation before the
	// second write because 6+6 > 10.
	r, _ := newTestRotator(t, 10, 3)
	if _, err := r.Write([]byte("aaaaaa")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("bbbbbb")); err != nil {
		t.Fatal(err)
	}

	active, _ := os.ReadFile(r.Path())
	if string(active) != "bbbbbb" {
		t.Fatalf("active = %q, want %q", active, "bbbbbb")
	}
	backup, err := os.ReadFile(r.Path() + ".1")
	if err != nil {
		t.Fatalf("backup .1: %v", err)
	}
	if string(backup) != "aaaaaa" {
		t.Fatalf("backup .1 = %q, want %q", backup, "aaaaaa")
	}
}

func TestRotationCascadeKeepsMaxBackups(t *testing.T) {
	r, _ := newTestRotator(t, 4, 2)
	// Each write of 4 bytes fills the file exactly; the next write forces
	// a rotation. After four writes we expect .1 and .2 to exist and .3
	// to be gone.
	for _, s := range []string{"aaaa", "bbbb", "cccc", "dddd"} {
		if _, err := r.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}

	b1, err := os.ReadFile(r.Path() + ".1")
	if err != nil {
		t.Fatalf(".1: %v", err)
	}
	if string(b1) != "cccc" {
		t.Fatalf(".1 = %q, want %q", b1, "cccc")
	}
	b2, err := os.ReadFile(r.Path() + ".2")
	if err != nil {
		t.Fatalf(".2: %v", err)
	}
	if string(b2) != "bbbb" {
		t.Fatalf(".2 = %q, want %q", b2, "bbbb")
	}
	if _, err := os.Stat(r.Path() + ".3"); !os.IsNotExist(err) {
		t.Fatalf(".3 should not exist, stat err = %v", err)
	}
}

func TestZeroBackupsTruncates(t *testing.T) {
	r, _ := newTestRotator(t, 4, 0)
	if _, err := r.Write([]byte("aaaa")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("bbbb")); err != nil {
		t.Fatal(err)
	}
	active, _ := os.ReadFile(r.Path())
	if string(active) != "bbbb" {
		t.Fatalf("active = %q, want %q", active, "bbbb")
	}
	if _, err := os.Stat(r.Path() + ".1"); !os.IsNotExist(err) {
		t.Fatalf(".1 should not exist with maxBackups=0")
	}
}

func TestNonPositiveMaxSizeDisablesRotation(t *testing.T) {
	r, _ := newTestRotator(t, 0, 3)
	for i := 0; i < 5; i++ {
		if _, err := r.Write([]byte("0123456789")); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(r.Path())
	if len(data) != 50 {
		t.Fatalf("len = %d, want 50", len(data))
	}
	if _, err := os.Stat(r.Path() + ".1"); !os.IsNotExist(err) {
		t.Fatalf(".1 should not exist when rotation is disabled")
	}
}

func TestRotateForcesRotation(t *testing.T) {
	r, _ := newTestRotator(t, 1000, 2)
	if _, err := r.Write([]byte("keep")); err != nil {
		t.Fatal(err)
	}
	if err := r.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := os.Stat(r.Path()); !os.IsNotExist(err) {
		t.Fatalf("active file should be gone after forced rotation")
	}
	b, err := os.ReadFile(r.Path() + ".1")
	if err != nil {
		t.Fatalf(".1: %v", err)
	}
	if string(b) != "keep" {
		t.Fatalf(".1 = %q, want %q", b, "keep")
	}
}

func TestRotateMissingFileIsNoop(t *testing.T) {
	r, _ := newTestRotator(t, 100, 2)
	if err := r.Rotate(); err != nil {
		t.Fatalf("Rotate on missing file: %v", err)
	}
	if _, err := os.Stat(r.Path() + ".1"); !os.IsNotExist(err) {
		t.Fatalf(".1 should not be created")
	}
}

func TestListBackupsSkipsGaps(t *testing.T) {
	r, dir := newTestRotator(t, 4, 4)
	// Create .1 and .3 manually, leaving a gap at .2.
	if err := os.WriteFile(filepath.Join(dir, "app.log.1"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.log.3"), []byte("three"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := r.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	want := []string{r.Path() + ".1", r.Path() + ".3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListBackups = %v, want %v", got, want)
	}
}

func TestParseBackupIndex(t *testing.T) {
	cases := []struct {
		name string
		want int
		ok   bool
	}{
		{"app.log.1", 1, true},
		{"app.log.12", 12, true},
		{"app.log", 0, false},
		{"app.log.0", 0, false},
		{"app.log.x", 0, false},
		{"other.log.1", 0, false},
		{"app.log.1.bak", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseBackupIndex("app.log", c.name)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseBackupIndex(%q) = (%d,%v), want (%d,%v)", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestSortBackupsNewestFirst(t *testing.T) {
	names := []string{"app.log.3", "app.log.10", "app.log.1", "app.log.2"}
	SortBackups("app.log", names)
	want := []string{"app.log.1", "app.log.2", "app.log.3", "app.log.10"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("sorted = %v, want %v", names, want)
	}
}

func TestSortBackupsPushesNonMatchesLast(t *testing.T) {
	names := []string{"zebra.txt", "app.log.2", "apple.txt", "app.log.1"}
	SortBackups("app.log", names)
	want := []string{"app.log.1", "app.log.2", "apple.txt", "zebra.txt"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("sorted = %v, want %v", names, want)
	}
}

func TestStringDoesNotTouchFilesystem(t *testing.T) {
	r := NewRotator("/nonexistent/dir/app.log", 10, 2)
	s := r.String()
	if !strings.Contains(s, "/nonexistent/dir/app.log") {
		t.Fatalf("String() = %q, missing path", s)
	}
	if !strings.Contains(s, "maxBackups=2") {
		t.Fatalf("String() = %q, missing maxBackups", s)
	}
}
