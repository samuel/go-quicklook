//go:build darwin || linux

package quicklook

import (
	"os"
	"syscall"
)

// tryLock locks a file until it's closed or the process ends. It returns false if the file is already locked.
func tryLock(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}
