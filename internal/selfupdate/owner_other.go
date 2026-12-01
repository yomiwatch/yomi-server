//go:build !unix

package selfupdate

import (
	"errors"
	"io/fs"
)

func fileOwner(fs.FileInfo) (int, int, error) {
	return 0, 0, errors.New("file owners are only known on Unix")
}
