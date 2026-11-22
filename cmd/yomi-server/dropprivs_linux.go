//go:build linux

package main

import (
	"fmt"
	"os"
	"syscall"
)

// dropToFileOwner makes a root process continue as the owner of path, so
// SQLite creates its -wal and -shm files with the same owner as the server
// (which runs as PUID/PGID). It does nothing for non-root processes.
func dropToFileOwner(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return nil
	}
	if err := syscall.Setgroups([]int{}); err != nil {
		return fmt.Errorf("drop groups: %w", err)
	}
	if err := syscall.Setgid(int(st.Gid)); err != nil {
		return fmt.Errorf("set group %d: %w", st.Gid, err)
	}
	if err := syscall.Setuid(int(st.Uid)); err != nil {
		return fmt.Errorf("set user %d: %w", st.Uid, err)
	}
	return nil
}
