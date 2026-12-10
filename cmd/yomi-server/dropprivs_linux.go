//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// dropToFileOwner makes a root process continue as the owner of path, so
// SQLite creates its -wal and -shm files with the same owner as the server
// (which runs as PUID/PGID). It does nothing for non-root processes.
//
// path must be a regular file, not a symlink: the server's user controls
// the folder and could otherwise point the database at a file of root's,
// which this root process would then write. When the file is root's but
// its folder is not, the folder's owner could still plant the -wal and
// -shm files, so the process drops to the folder's owner instead.
func dropToFileOwner(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	di, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return err
	}
	fst, ok1 := fi.Sys().(*syscall.Stat_t)
	dst, ok2 := di.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 {
		return fmt.Errorf("cannot read the owner of %s", path)
	}
	uid, gid, drop := dropTarget(fst.Uid, fst.Gid, dst.Uid, dst.Gid)
	if !drop {
		return nil
	}
	if err := syscall.Setgroups([]int{}); err != nil {
		return fmt.Errorf("drop groups: %w", err)
	}
	if err := syscall.Setgid(int(gid)); err != nil {
		return fmt.Errorf("set group %d: %w", gid, err)
	}
	if err := syscall.Setuid(int(uid)); err != nil {
		return fmt.Errorf("set user %d: %w", uid, err)
	}
	return nil
}

// dropTarget is the user a root process continues as, given the owners of
// the database file and of its folder: the file's owner, or the folder's
// when the file is root's; drop is false when both are root's.
func dropTarget(fileUID, fileGID, dirUID, dirGID uint32) (uid, gid uint32, drop bool) {
	switch {
	case fileUID != 0:
		return fileUID, fileGID, true
	case dirUID != 0:
		return dirUID, dirGID, true
	default:
		return 0, 0, false
	}
}
