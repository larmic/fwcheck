//go:build unix

package run

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestLock(t *testing.T) {
	lockPoll = 5 * time.Millisecond
	t.Cleanup(func() { lockPoll = time.Second })
	dir := t.TempDir()

	unlock, err := Lock(dir, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir, 0, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("second lock: err = %v, want ErrBusy", err)
	}
	waited := 0
	if _, err := Lock(dir, 20*time.Millisecond, func() { waited++ }); !errors.Is(err, ErrBusy) || waited != 1 {
		t.Fatalf("lock with wait: err = %v, waiting called %d times; want ErrBusy after saying once that it waits", err, waited)
	}

	// released while waiting: the waiting run goes on
	go func() { time.Sleep(20 * time.Millisecond); unlock() }()
	unlock2, err := Lock(dir, time.Second, func() { waited++ })
	if err != nil || waited != 2 {
		t.Fatalf("lock after release: err = %v, waited %d", err, waited)
	}
	unlock2()

	// no namespaces directory: nothing to lock, the run reports the missing namespaces itself
	unlock3, err := Lock(filepath.Join(dir, "missing"), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	unlock3()
}
