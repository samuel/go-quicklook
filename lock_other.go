//go:build !darwin && !linux

package quicklook

import "os"

// tryLock returns false because only extensions need locks, which require macOS.
func tryLock(*os.File) bool { return false }
