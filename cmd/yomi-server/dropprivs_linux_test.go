//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDropTarget(t *testing.T) {
	for _, c := range []struct {
		name             string
		fileUID, fileGID uint32
		dirUID, dirGID   uint32
		wantUID, wantGID uint32
		wantDrop         bool
	}{
		{"file of the server's user", 99, 100, 99, 100, 99, 100, true},
		{"root's file in the server's folder", 0, 0, 99, 100, 99, 100, true},
		{"root's file in root's folder", 0, 0, 0, 0, 0, 0, false},
	} {
		uid, gid, drop := dropTarget(c.fileUID, c.fileGID, c.dirUID, c.dirGID)
		if uid != c.wantUID || gid != c.wantGID || drop != c.wantDrop {
			t.Errorf("%s: %d %d %v, want %d %d %v", c.name, uid, gid, drop, c.wantUID, c.wantGID, c.wantDrop)
		}
	}
}

func TestDropToFileOwnerRefusesSymlink(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the check runs for root only")
	}
	dir := t.TempDir()
	db := filepath.Join(dir, "yomi.db")
	if err := os.Symlink("/etc/passwd", db); err != nil {
		t.Fatal(err)
	}
	if err := dropToFileOwner(db); err == nil {
		t.Fatal("a symlinked database was accepted")
	}
}
