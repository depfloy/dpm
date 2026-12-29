package log

import (
	"fmt"
	"os"
	"syscall"
)

// The log tree belongs to the application's user; the daemon reads and writes
// it as root. Anything that user can turn into a symlink is therefore a way to
// point root at a file of their choosing: a link at the log file made the
// daemon append to it, a link at the process's directory made it create files
// elsewhere, and a link read back through the logs endpoint returned a file
// the caller could never have opened.
//
// These helpers refuse links instead of following them. They narrow the
// window rather than close it for good — the directory can still be swapped
// between the check and the open — and the lasting fix is a log tree the
// application's user cannot write to.

// OpenNoFollow opens a log file for reading and refuses a symlink.
func OpenNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}

// EnsureRealDir creates dir if needed and refuses it when it is a symlink.
func EnsureRealDir(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	return CheckRealDir(dir)
}

// CheckRealDir refuses a path that is a symlink or not a directory.
func CheckRealDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("log directory %s is not a real directory", dir)
	}

	return nil
}
