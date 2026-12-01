//go:build unix

package selfupdate

import (
	"fmt"
	"io/fs"
	"syscall"
)

func fileOwner(fi fs.FileInfo) (int, int, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, fmt.Errorf("no owner for %s", fi.Name())
	}
	return int(st.Uid), int(st.Gid), nil
}
