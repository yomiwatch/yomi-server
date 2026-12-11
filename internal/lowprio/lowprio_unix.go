//go:build linux || darwin

// Package lowprio runs a child process at the lowest priority.
package lowprio

import "syscall"

// Process gives process pid the lowest CPU priority (nice 19) and, on Linux,
// the idle I/O class. Failing is harmless: the process just runs at normal
// priority.
func Process(pid int) {
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, pid, 19)
	ioIdle(pid)
}
