package log

import (
	"os"
	"path/filepath"
	"testing"
)

// The log directory is owned by the application's user and the daemon writes
// into it as root. A symlink at the log path must not redirect that write.
func TestOpenFileRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "out.log")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	rw := &RotatingWriter{path: link}
	if err := rw.openFile(); err == nil {
		rw.file.Close()
		t.Fatal("opened a log file through a symlink")
	}

	data, _ := os.ReadFile(target)
	if string(data) != "keep" {
		t.Fatalf("symlink target was modified: %q", data)
	}
}
