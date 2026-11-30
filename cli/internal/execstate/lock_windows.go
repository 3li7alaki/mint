package execstate

import "os"

// Windows ships no release binary; this keeps the package building, like verify/lock_windows.go.
func lockFile(file *os.File) error {
	return nil
}

func unlockFile(file *os.File) error {
	return nil
}
