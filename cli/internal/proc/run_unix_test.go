//go:build !windows

package proc

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunCommandTimeoutKillsProcessGroup(t *testing.T) {
	start := time.Now()
	stdout, stderr, exceeded, timedOut, err := RunCommand(t.TempDir(), `sleep 30 & printf '%s %s\n' "$$" "$!"; wait`, nil, 200*time.Millisecond)
	if err == nil || !timedOut || exceeded || len(stderr) != 0 || time.Since(start) > 3*time.Second {
		t.Fatalf("stdout=%q stderr=%q exceeded=%v timedOut=%v err=%v", stdout, stderr, exceeded, timedOut, err)
	}
	var shell, child int
	if n, err := fmt.Sscanf(string(stdout), "%d %d", &shell, &child); err != nil || n != 2 || shell <= 0 || child <= 0 {
		t.Fatalf("missing process IDs: %q, %v", stdout, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-shell, syscall.SIGKILL) })
	for _, pid := range []int{shell, child} {
		deadline := time.Now().Add(2 * time.Second)
		for Alive(pid) {
			// An orphan may remain a zombie until its new parent reaps it.
			status, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
			if err == nil && strings.HasPrefix(strings.TrimSpace(string(status)), "Z") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("process %d survived timeout (status=%q, err=%v)", pid, status, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestRunCommandReportsStdoutOverflow(t *testing.T) {
	start := time.Now()
	stdout, _, exceeded, timedOut, _ := RunCommand(t.TempDir(), "cat /dev/zero", nil, 3*time.Second)
	if !exceeded || timedOut || len(stdout) != 1<<20 || time.Since(start) > 3*time.Second {
		t.Fatalf("stdout bytes=%d exceeded=%v timedOut=%v elapsed=%s", len(stdout), exceeded, timedOut, time.Since(start))
	}
}
