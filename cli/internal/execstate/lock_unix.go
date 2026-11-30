//go:build !windows

package execstate

import (
	"os"
	"syscall"
)

// flock, not O_EXCL: the kernel drops the lock when its holder dies, so a crashed mint can no
// longer leave an attempt locked forever (saqr p3, 2026-11-21). Matches verify/lock_unix.go.
func lockFile(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func unlockFile(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}
