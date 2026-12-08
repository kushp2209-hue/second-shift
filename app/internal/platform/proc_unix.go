//go:build !windows

package platform

import (
	"errors"
	"syscall"
)

// ProcessAlive reports whether a process with this pid exists.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// DetachedProcAttr starts a child in its own session, so it survives the
// parent being killed together with its process group.
func DetachedProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

// DetachedProcAttrFallback is the same as DetachedProcAttr on Unix.
func DetachedProcAttrFallback() *syscall.SysProcAttr { return DetachedProcAttr() }
