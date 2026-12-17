//go:build unix

package pareakit

import "syscall"

// raiseOpenFiles makes sure the process may have n files open, raising the
// soft limit if it can. It reports whether it may.
func raiseOpenFiles(n uint64) bool {
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		return false
	}
	if uint64(lim.Cur) >= n {
		return true
	}
	if uint64(lim.Max) < n {
		return false
	}
	lim.Cur = n
	return syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim) == nil
}
