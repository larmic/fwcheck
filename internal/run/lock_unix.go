//go:build unix

package run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockPoll is how often Lock tries again while another run holds the lock.
var lockPoll = time.Second

// Lock makes sure only one run at a time uses the networks: two runs would open the same test ports
// in the same namespaces, and the second would fail with "address already in use". It takes an
// exclusive lock (flock) on dir, the directory of the namespaces, which every run on this machine
// sees and which needs no write access. When another run holds it, Lock tries again for up to wait
// and calls waiting once, then gives up with ErrBusy. A missing dir is no lock: then there are no
// namespaces either, and the run says so itself.
func Lock(dir string, wait time.Duration, waiting func()) (unlock func(), err error) {
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err == nil {
		defer func() { _ = root.Close() }()
		var f *os.File
		f, err = root.Open(filepath.Base(dir))
		if err == nil {
			return lock(dir, f, wait, waiting)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	}
	return nil, fmt.Errorf("lock %s: %w", dir, err)
}

func lock(dir string, f *os.File, wait time.Duration, waiting func()) (unlock func(), err error) {
	conn, err := f.SyscallConn()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	flock := func(how int) error {
		var ferr error
		if err := conn.Control(func(fd uintptr) { ferr = syscall.Flock(int(fd), how) }); err != nil {
			return err
		}
		return ferr
	}

	deadline := time.Now().Add(wait)
	for told := false; ; {
		err := flock(syscall.LOCK_EX | syscall.LOCK_NB)
		switch {
		case err == nil:
			return func() { _ = flock(syscall.LOCK_UN); _ = f.Close() }, nil
		case !errors.Is(err, syscall.EWOULDBLOCK):
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", dir, err)
		case !time.Now().Before(deadline):
			_ = f.Close()
			return nil, ErrBusy
		}
		if !told && waiting != nil {
			waiting()
			told = true
		}
		time.Sleep(lockPoll)
	}
}
