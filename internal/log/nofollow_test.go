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

// The same applies one level up: the process's own log directory can be a link
// to a directory the application's user cannot write to.
func TestOpenFileRefusesSymlinkedDirectory(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(root, "app")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	rw := &RotatingWriter{path: filepath.Join(link, "current.log")}
	if err := rw.openFile(); err == nil {
		rw.file.Close()
		t.Fatal("created a log file through a symlinked directory")
	}

	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Fatalf("a file was created in the link target: %v", entries)
	}
}

func TestOpenNoFollowRefusesSymlinkOnRead(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("root only"), 0o600); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "current.log")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}

	if f, err := OpenNoFollow(link); err == nil {
		f.Close()
		t.Fatal("read a log file through a symlink")
	}
}
