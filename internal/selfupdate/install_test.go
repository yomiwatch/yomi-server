package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func tarball(t *testing.T, add func(tw *tar.Writer)) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add(tw)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func addFile(tw *tar.Writer, name string, data []byte) {
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg})
	tw.Write(data)
}

func TestReadTarball(t *testing.T) {
	const dir = "yomi-server_1.0.0_linux_amd64"
	data := tarball(t, func(tw *tar.Writer) {
		addFile(tw, "other/yomi-server", []byte("\x7fELF wrong folder"))
		tw.WriteHeader(&tar.Header{Name: dir + "/yomi-server.service", Linkname: "/etc/shadow", Typeflag: tar.TypeSymlink})
		addFile(tw, dir+"/yomi-server", []byte("\x7fELF right"))
		addFile(tw, dir+"/SCHEMA_VERSION", []byte("18\n"))
	})
	r, err := ReadTarball(data, dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Binary) != "\x7fELF right" || r.Unit != nil || r.Schema != 18 {
		t.Fatalf("ReadTarball = %q, unit %q, schema %d", r.Binary, r.Unit, r.Schema)
	}

	bad := tarball(t, func(tw *tar.Writer) {
		addFile(tw, dir+"/yomi-server", []byte("\x7fELF"))
		addFile(tw, dir+"/SCHEMA_VERSION", []byte("eighteen"))
	})
	if _, err := ReadTarball(bad, dir); err == nil {
		t.Fatal("SCHEMA_VERSION that is not a number: want an error")
	}
	if _, err := ReadTarball([]byte("not gzip"), dir); err == nil {
		t.Fatal("not a tarball: want an error")
	}
}

func TestRestoreDB(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "yomi.db")
	backup := filepath.Join(dir, "backup.db")
	os.WriteFile(dbPath, []byte("migrated"), 0o644)
	os.WriteFile(dbPath+"-wal", []byte("wal"), 0o644)
	os.WriteFile(backup, []byte("backup"), 0o644)
	var got []any
	chown := func(f *os.File, uid, gid int) error {
		got = append(got, f.Name(), uid, gid)
		return nil
	}

	// A symlink (the service user owns the folder) is never followed.
	link := filepath.Join(dir, "link.db")
	os.Symlink(backup, link)
	if err := RestoreDB(link, dbPath, 7, 8, chown); err == nil {
		t.Fatal("RestoreDB from a symlink: want an error")
	}
	if b, _ := os.ReadFile(dbPath); string(b) != "migrated" || got != nil {
		t.Fatalf("database %q, chown %v after a refused restore", b, got)
	}

	if err := RestoreDB(backup, dbPath, 7, 8, chown); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dbPath); string(b) != "backup" {
		t.Errorf("database = %q, want the backup", b)
	}
	if fi, _ := os.Lstat(dbPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if _, err := os.Lstat(dbPath + "-wal"); err == nil {
		t.Error("stale -wal left")
	}
	if len(got) != 3 || got[0] != dbPath+".restore-tmp" || got[1] != 7 || got[2] != 8 {
		t.Errorf("chown %v, want the temporary file by descriptor, 7, 8", got)
	}
}
