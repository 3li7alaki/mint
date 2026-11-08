//go:build !windows

package proc

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const outputLimit = 1 << 20 // Bound each output stream to 1 MiB.

var wallNow = time.Now
var wallTicks = func() (<-chan time.Time, func()) {
	ticker := time.NewTicker(time.Second)
	return ticker.C, ticker.Stop
}

// RunCommand bounds execution time and output, killing the process group on cancellation.
func RunCommand(root, command string, stdin []byte, timeout time.Duration) (stdout, stderr []byte, exceeded, timedOut bool, err error) {
	start := wallNow().Round(0) // Wall time includes system sleep; monotonic time may not.
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	// Bound inherited pipes if a descendant outlives the shell or escapes its process group.
	cmd.WaitDelay = time.Second
	out := boundedOutput{onLimit: cancel}
	var errOut boundedOutput
	cmd.Stdout, cmd.Stderr = &out, &errOut
	watchDone := make(chan struct{})
	var wallTimedOut bool
	go func() {
		defer close(watchDone)
		ticks, stop := wallTicks()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks:
				if wallNow().Sub(start) >= timeout {
					wallTimedOut = true
					cancel()
					return
				}
			}
		}
	}()
	err = cmd.Run()
	cancel()
	<-watchDone
	if err != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return out.buffer.Bytes(), errOut.buffer.Bytes(), out.exceeded, wallTimedOut || ctx.Err() == context.DeadlineExceeded, err
}

type boundedOutput struct {
	buffer   bytes.Buffer
	exceeded bool
	onLimit  func()
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := outputLimit - b.buffer.Len()
	if n > remaining {
		if !b.exceeded && b.onLimit != nil {
			b.onLimit()
		}
		b.exceeded = true
		p = p[:remaining]
	}
	_, _ = b.buffer.Write(p)
	// Drain excess output while cancellation kills the command; stderr only truncates.
	return n, nil
}
