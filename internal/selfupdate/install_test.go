package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
