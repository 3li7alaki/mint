//go:build !windows

package proc

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func fakeWallClock(t *testing.T) (*atomic.Int64, chan time.Time, <-chan struct{}) {
	t.Helper()
	oldNow, oldTicks := wallNow, wallTicks
	t.Cleanup(func() { wallNow, wallTicks = oldNow, oldTicks })
	start := time.Now()
	var elapsed atomic.Int64
	ticks := make(chan time.Time)
	stopped := make(chan struct{})
	wallNow = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	wallTicks = func() (<-chan time.Time, func()) {
		return ticks, func() { close(stopped) }
	}
	return &elapsed, ticks, stopped
}

func TestRunCommandWallClockTimeoutKillsProcessGroup(t *testing.T) {
	elapsed, ticks, stopped := fakeWallClock(t)
	root := t.TempDir()
	readyPath := filepath.Join(root, "ready")
	if err := syscall.Mkfifo(readyPath, 0600); err != nil {
		t.Fatal(err)
	}
	ready, err := os.OpenFile(readyPath, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ready.Close() })
	t.Setenv("MINT_WALLCLOCK_READY", readyPath)
	const timeout = 5 * time.Second
	jumped := make(chan error, 1)
	returned := make(chan struct{})
	go func() {
		var shell, child int
		_, err := fmt.Fscanf(ready, "%d %d\n", &shell, &child)
		if err == nil {
			elapsed.Store(int64(timeout + time.Second))
			select {
			case ticks <- time.Time{}:
			case <-stopped:
			case <-returned:
			}
		}
		jumped <- err
	}()
	start := time.Now()
	stdout, stderr, exceeded, timedOut, err := RunCommand(root, `sleep 30 & printf '%s %s\n' "$$" "$!" > "$MINT_WALLCLOCK_READY"; wait`, nil, timeout)
	close(returned)
	_ = ready.Close()
	if readErr := <-jumped; readErr != nil {
		t.Fatal(readErr)
	}
	if err == nil || !timedOut || exceeded || len(stdout) != 0 || len(stderr) != 0 || time.Since(start) >= timeout {
		t.Fatalf("stdout=%q stderr=%q exceeded=%v timedOut=%v err=%v elapsed=%s", stdout, stderr, exceeded, timedOut, err, time.Since(start))
	}
	select {
	case <-stopped:
	default:
		t.Fatal("wall-clock watcher did not stop before RunCommand returned")
	}
}

func TestRunCommandSuccessStopsWallClockWatcher(t *testing.T) {
	elapsed, ticks, stopped := fakeWallClock(t)
	stdout, stderr, exceeded, timedOut, err := RunCommand(t.TempDir(), `cat; printf 'diagnostic' >&2`, []byte("input"), time.Minute)
	if err != nil || exceeded || timedOut || string(stdout) != "input" || string(stderr) != "diagnostic" {
		t.Fatalf("stdout=%q stderr=%q exceeded=%v timedOut=%v err=%v", stdout, stderr, exceeded, timedOut, err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("wall-clock ticker did not stop before RunCommand returned")
	}
	elapsed.Store(int64(time.Hour))
	select {
	case ticks <- time.Time{}:
		t.Fatal("wall-clock watcher still receives ticks after command exit")
	default:
	}
}
