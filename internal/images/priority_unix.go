//go:build linux || darwin

package images

import "syscall"

// lowerPriority gives process pid the lowest CPU priority (nice 19).
// Failing is harmless: the process just runs at normal priority.
func lowerPriority(pid int) {
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, pid, 19)
}
