package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Release is what "yomi-server update" takes from a release tarball.
type Release struct {
	Binary []byte
	Unit   []byte // yomi-server.service; nil when the tarball has none
	// Schema is the schema version the release migrates to (its
	// SCHEMA_VERSION file); 0 when the tarball has none.
	Schema int
}

const (
	maxBinary = 512 << 20
	maxSmall  = 1 << 20
)

// ReadTarball reads yomi-server, yomi-server.service and SCHEMA_VERSION from
// the folder dir (yomi-server_<version>_linux_<arch>) of a .tar.gz. Only
// regular files with exactly these names count; nothing is written to disk.
func ReadTarball(data []byte, dir string) (Release, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return Release{}, fmt.Errorf("read tarball: %w", err)
	}
	tr := tar.NewReader(gz)
	var r Release
	var schema []byte
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Release{}, fmt.Errorf("read tarball: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		var dst *[]byte
		limit := int64(maxSmall)
		switch h.Name {
		case dir + "/yomi-server":
			dst, limit = &r.Binary, maxBinary
		case dir + "/yomi-server.service":
			dst = &r.Unit
		case dir + "/SCHEMA_VERSION":
			dst = &schema
		default:
			continue
		}
		if h.Size > limit {
			return Release{}, fmt.Errorf("read tarball: %s is too large", h.Name)
		}
		b, err := io.ReadAll(io.LimitReader(tr, limit))
		if err != nil {
			return Release{}, fmt.Errorf("read tarball: %w", err)
		}
		*dst = b
	}
	if len(r.Binary) == 0 {
		return Release{}, fmt.Errorf("the tarball has no %s/yomi-server", dir)
	}
	if !bytes.HasPrefix(r.Binary, []byte("\x7fELF")) {
		return Release{}, errors.New("yomi-server in the tarball is not a Linux program")
	}
	if schema != nil {
		n, err := strconv.Atoi(strings.TrimSpace(string(schema)))
		if err != nil || n <= 0 {
			return Release{}, fmt.Errorf("SCHEMA_VERSION in the tarball is not a version: %q", schema)
		}
		r.Schema = n
	}
	return r, nil
}

// writeFileSync writes data to a new file p with mode perm and syncs it.
func writeFileSync(p string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(p)
		return err
	}
	if err := f.Chmod(perm); err != nil { // the umask may have taken bits off
		f.Close()
		os.Remove(p)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(p)
		return err
	}
	return f.Close()
}

// syncDir makes renames in dir durable; best effort.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// replaceFile puts data at p atomically: written to a temporary file next
// to it, then renamed over p.
func replaceFile(p string, data []byte, perm fs.FileMode) error {
	tmp := p + ".update-tmp"
	os.Remove(tmp)
	if err := writeFileSync(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(filepath.Dir(p))
	return nil
}

// keepPrevious makes p.previous a copy of p (a hard link when possible),
// replacing an older p.previous atomically.
func keepPrevious(p string) error {
	prev := p + ".previous"
	tmp := prev + ".update-tmp"
	os.Remove(tmp)
	if err := os.Link(p, tmp); err != nil {
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		fi, serr := os.Stat(p)
		if serr != nil {
			return serr
		}
		if err := writeFileSync(tmp, data, fi.Mode().Perm()); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, prev); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// putPreviousBack puts p.previous back at p (p.previous stays).
func putPreviousBack(p string) error {
	prev := p + ".previous"
	tmp := p + ".update-tmp"
	os.Remove(tmp)
	if err := os.Link(prev, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(filepath.Dir(p))
	return nil
}

// InstallBinary keeps the binary at bin as bin.previous and puts data in
// its place (mode 0755) with an atomic rename, so bin is never missing.
func InstallBinary(bin string, data []byte) error {
	if err := keepPrevious(bin); err != nil {
		return fmt.Errorf("keep the current binary as %s.previous: %w", bin, err)
	}
	if err := replaceFile(bin, data, 0o755); err != nil {
		return fmt.Errorf("install the new binary: %w", err)
	}
	return nil
}

// RestoreBinary puts bin.previous back at bin.
func RestoreBinary(bin string) error {
	if err := putPreviousBack(bin); err != nil {
		return fmt.Errorf("put %s.previous back: %w", bin, err)
	}
	return nil
}

// InstallUnit replaces the unit file at p with data when it exists and its
// bytes differ, keeping the old one as p.previous. It reports whether it
// replaced the file. A unit that is not at p (installed elsewhere, or not
// at all) is left alone.
func InstallUnit(p string, data []byte) (bool, error) {
	if data == nil {
		return false, nil
	}
	old, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", p, err)
	}
	if bytes.Equal(old, data) {
		return false, nil
	}
	if err := keepPrevious(p); err != nil {
		return false, fmt.Errorf("keep %s.previous: %w", p, err)
	}
	if err := replaceFile(p, data, 0o644); err != nil {
		return false, fmt.Errorf("install %s: %w", p, err)
	}
	return true, nil
}

// RestoreUnit puts p.previous back at p.
func RestoreUnit(p string) error {
	if err := putPreviousBack(p); err != nil {
		return fmt.Errorf("put %s.previous back: %w", p, err)
	}
	return nil
}

// dbSidecars are the files SQLite keeps next to a WAL-mode database.
var dbSidecars = []string{"-wal", "-shm"}

// RegularFile reports an error unless p itself (not a symlink's target)
// is a regular file. The config folder belongs to the service user, who
// could put a symlink there to make root read or write another file.
func RegularFile(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", p)
	}
	return nil
}

// openRegular opens p for reading only when p is a regular file and not a
// symlink; the open file is checked to be the one that was looked at.
func openRegular(p string) (*os.File, error) {
	lfi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !lfi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil || !os.SameFile(lfi, fi) {
		f.Close()
		return nil, fmt.Errorf("%s changed while it was opened", p)
	}
	return f, nil
}

// Owner returns the uid and gid of p itself, which must be a regular file.
func Owner(p string) (uid, gid int, err error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return 0, 0, err
	}
	if !fi.Mode().IsRegular() {
		return 0, 0, fmt.Errorf("%s is not a regular file", p)
	}
	return fileOwner(fi)
}

// RestoreDB replaces the database at dbPath with a copy of backup (a
// regular file, never followed through a symlink), mode 0600 and given to
// uid:gid through the open file (chown, by descriptor, so no path is
// followed) before it is renamed into place. Stale -wal and -shm files of
// the replaced database are removed first: SQLite would otherwise apply
// them to the restored file. The service must be stopped.
func RestoreDB(backup, dbPath string, uid, gid int, chown func(f *os.File, uid, gid int) error) error {
	src, err := openRegular(backup)
	if err != nil {
		return fmt.Errorf("read backup: %w", err)
	}
	defer src.Close()
	tmp := dbPath + ".restore-tmp"
	os.Remove(tmp) // removes a symlink itself, never its target
	dst, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("copy backup: %w", err)
	}
	fail := func(what string, err error) error {
		dst.Close()
		os.Remove(tmp)
		return fmt.Errorf("%s: %w", what, err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		return fail("copy backup", err)
	}
	if err := dst.Chmod(0o600); err != nil {
		return fail("copy backup", err)
	}
	if err := chown(dst, uid, gid); err != nil {
		return fail("give the restored database to the service user", err)
	}
	if err := dst.Sync(); err != nil {
		return fail("copy backup", err)
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("copy backup: %w", err)
	}
	for _, s := range dbSidecars {
		if err := os.Remove(dbPath + s); err != nil && !errors.Is(err, fs.ErrNotExist) {
			os.Remove(tmp)
			return fmt.Errorf("remove %s%s: %w", dbPath, s, err)
		}
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("restore backup: %w", err)
	}
	syncDir(filepath.Dir(dbPath))
	return nil
}

// MoveDB renames the database at from (with its -wal and -shm) to to,
// replacing stale -wal and -shm files at to. When a rename fails, the files
// already moved are moved back, so the database is never split from its
// -wal. The service must be stopped.
func MoveDB(from, to string) error {
	for _, s := range dbSidecars {
		if err := os.Remove(to + s); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	var moved []string
	for _, s := range append([]string{""}, dbSidecars...) {
		err := os.Rename(from+s, to+s)
		if err == nil {
			moved = append(moved, s)
			continue
		}
		if s != "" && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		for _, m := range moved {
			os.Rename(to+m, from+m)
		}
		return fmt.Errorf("move %s%s: %w", from, s, err)
	}
	syncDir(filepath.Dir(to))
	return nil
}

// Outcome is how a restarted service turned out.
type Outcome int

const (
	Healthy  Outcome = iota // the health check passed
	Failed                  // the service failed, stopped or was restarted by systemd
	Starting                // neither within the time limit: still starting
)

// Waiter waits for a restarted service.
type Waiter struct {
	Systemd Systemd
	Healthy func(ctx context.Context) error
	Now     func() time.Time
	Sleep   func(ctx context.Context, d time.Duration) error
	Limit   time.Duration // how long to wait at most
	Poll    time.Duration // between checks
}

// Wait checks the service right after a restart until it is healthy, has
// failed, or Limit has passed. Failed means systemd reports it failed or
// inactive (the process ended), or NRestarts grew since the first check
// (it crashed and systemd started it again). A slow start is not a failure.
// The string says why it failed.
func (w Waiter) Wait(ctx context.Context) (Outcome, string) {
	start := w.Now()
	base := -1
	for {
		if err := w.Healthy(ctx); err == nil {
			return Healthy, ""
		}
		// systemctl show must still answer after Ctrl-C, so a failed start
		// is seen and rolled back.
		active, n, err := w.Systemd.State(context.WithoutCancel(ctx))
		if err == nil {
			switch {
			case active == "failed" || active == "inactive":
				return Failed, "the service is " + active
			case base < 0:
				base = n
			case n > base:
				return Failed, "the service crashed and systemd restarted it"
			}
		}
		if w.Now().Sub(start) >= w.Limit {
			return Starting, ""
		}
		if err := w.Sleep(ctx, w.Poll); err != nil {
			return Starting, ""
		}
	}
}
