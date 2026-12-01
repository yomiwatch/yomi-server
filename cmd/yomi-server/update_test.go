package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/yomiwatch/yomi-server/internal/selfupdate"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
)

// fakeSystemd records the calls; onRestart runs at every Restart (n counts
// from 1) and can simulate what the started binary does.
type fakeSystemd struct {
	mu        sync.Mutex
	calls     []string
	onRestart func(n int) error
	restarts  int
	state     func() (string, int, error)
	stopErr   error
}

// errCancelled is what systemctl run through exec.CommandContext gives
// on a cancelled context: the fake fails every call the same way.
var errCancelled = errors.New("context cancelled before systemctl ran")

func (f *fakeSystemd) record(c string) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

func (f *fakeSystemd) Restart(ctx context.Context) error {
	if ctx.Err() != nil {
		f.record("restart-cancelled")
		return errCancelled
	}
	f.record("restart")
	f.restarts++
	if f.onRestart != nil {
		return f.onRestart(f.restarts)
	}
	return nil
}

func (f *fakeSystemd) Stop(ctx context.Context) error {
	if ctx.Err() != nil {
		f.record("stop-cancelled")
		return errCancelled
	}
	if f.stopErr != nil {
		f.record("stop-failed")
		return f.stopErr
	}
	f.record("stop")
	return nil
}

func (f *fakeSystemd) DaemonReload(ctx context.Context) error {
	if ctx.Err() != nil {
		f.record("daemon-reload-cancelled")
		return errCancelled
	}
	f.record("daemon-reload")
	return nil
}

func (f *fakeSystemd) State(ctx context.Context) (string, int, error) {
	if ctx.Err() != nil {
		return "", 0, errCancelled
	}
	if f.state != nil {
		return f.state()
	}
	return "active", 0, nil
}

func (f *fakeSystemd) Calls() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, ",")
}

const testArch = "amd64"

var (
	oldBinary = []byte("\x7fELF old yomi-server")
	newBinary = []byte("\x7fELF new yomi-server")
	oldUnit   = []byte("[Service]\nExecStart=/usr/local/bin/yomi-server\n")
	newUnit   = []byte("[Service]\nExecStart=/usr/local/bin/yomi-server\nRestart=on-failure\n")
)

// release is what the fake GitHub serves for one version.
type release struct {
	tarball, sums, sig []byte
}

// makeRelease builds a signed release of version v holding files (name in
// the tarball folder → content); a nil value leaves the file out.
func makeRelease(t *testing.T, priv ed25519.PrivateKey, v string, files map[string][]byte) release {
	t.Helper()
	dir := fmt.Sprintf("yomi-server_%s_linux_%s", v, testArch)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: dir + "/", Typeflag: tar.TypeDir, Mode: 0o755})
	for name, data := range files {
		if data == nil {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: dir + "/" + name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(data)
	}
	tw.Close()
	gz.Close()
	tarball := buf.Bytes()
	h := sha256.Sum256(tarball)
	sums := []byte(hex.EncodeToString(h[:]) + "  " + dir + ".tar.gz\n" +
		strings.Repeat("0", 64) + "  yomi-server_" + v + "_linux_arm64.tar.gz\n")
	sig := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums)) + "\n")
	return release{tarball: tarball, sums: sums, sig: sig}
}

type updateTest struct {
	t        *testing.T
	u        *updater
	sd       *fakeSystemd
	bin      string
	unit     string
	config   string
	priv     ed25519.PrivateKey
	versions string // body of versions.json
	releases map[string]release
	stdout   bytes.Buffer
	stderr   bytes.Buffer
	env      map[string]string
	chowned  []string
	owner    [2]int // uid, gid of the last chown
	clock    time.Time
	healthy  func() error
}

func newUpdateTest(t *testing.T, current string) *updateTest {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ut := &updateTest{
		t:        t,
		sd:       &fakeSystemd{},
		bin:      filepath.Join(root, "bin", "yomi-server"),
		unit:     filepath.Join(root, "systemd", "yomi-server.service"),
		config:   filepath.Join(root, "config"),
		priv:     priv,
		releases: map[string]release{},
		env:      map[string]string{},
		clock:    time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
	for _, d := range []string{filepath.Dir(ut.bin), filepath.Dir(ut.unit), filepath.Join(ut.config, "backups")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(ut.bin, oldBinary, 0o755)
	os.WriteFile(ut.unit, oldUnit, 0o644)
	envFile := filepath.Join(root, "yomi.env")
	os.WriteFile(envFile, []byte("# settings\nYOMI_CONFIG_DIR="+ut.config+"\nYOMI_PORT=8123\n"), 0o600)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/versions.json" {
			if ut.versions == "" {
				http.Error(w, "gone", http.StatusInternalServerError)
				return
			}
			w.Write([]byte(ut.versions))
			return
		}
		// /download/v<version>/<file>
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/download/"), "/")
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		rel, ok := ut.releases[strings.TrimPrefix(parts[0], "v")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch {
		case parts[1] == "SHA256SUMS":
			w.Write(rel.sums)
		case parts[1] == "SHA256SUMS.sig":
			w.Write(rel.sig)
		case parts[1] == "yomi-server_"+strings.TrimPrefix(parts[0], "v")+"_linux_"+testArch+".tar.gz":
			w.Write(rel.tarball)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	ut.env["YOMI_UPDATE_URL"] = srv.URL + "/versions.json"
	ut.env["YOMI_INSTALL"] = "linux"

	ut.u = &updater{
		version:     current,
		getenv:      func(k string) string { return ut.env[k] },
		envFile:     envFile,
		isRoot:      func() bool { return true },
		executable:  func() (string, error) { return ut.bin, nil },
		unitPath:    ut.unit,
		lockPath:    filepath.Join(root, "update.lock"),
		client:      srv.Client(),
		releaseBase: srv.URL + "/download/",
		keys:        []string{base64.StdEncoding.EncodeToString(pub)},
		arch:        testArch,
		systemd:     ut.sd,
		healthy: func(_ context.Context, port int) error {
			if port != 8123 {
				return fmt.Errorf("health check on port %d, want 8123 from yomi.env", port)
			}
			if ut.healthy != nil {
				return ut.healthy()
			}
			if ut.sd.restarts == 0 {
				return errors.New("not started")
			}
			return nil
		},
		chown: func(f *os.File, uid, gid int) error {
			ut.chowned = append(ut.chowned, f.Name())
			ut.owner = [2]int{uid, gid}
			return nil
		},
		now:   func() time.Time { return ut.clock },
		sleep: func(_ context.Context, d time.Duration) error { ut.clock = ut.clock.Add(d); return nil },
		wait:  10 * time.Minute,
		poll:  2 * time.Second,
		stdin: strings.NewReader(""),
	}
	ut.u.stdout = &ut.stdout
	ut.u.stderr = &ut.stderr
	return ut
}

func (ut *updateTest) addRelease(v string, files map[string][]byte) {
	ut.releases[v] = makeRelease(ut.t, ut.priv, v, files)
}

func (ut *updateTest) run(args ...string) int {
	ut.t.Helper()
	return ut.runCtx(context.Background(), args...)
}

func (ut *updateTest) runCtx(ctx context.Context, args ...string) int {
	ut.t.Helper()
	ut.stdout.Reset()
	ut.stderr.Reset()
	code := ut.u.run(ctx, args)
	ut.t.Logf("update %v: exit %d\nstdout: %s\nstderr: %s", args, code, ut.stdout.String(), ut.stderr.String())
	return code
}

func (ut *updateTest) output() string { return ut.stdout.String() + ut.stderr.String() }

func (ut *updateTest) dbPath() string { return filepath.Join(ut.config, "yomi.db") }

func (ut *updateTest) backups() string { return filepath.Join(ut.config, "backups") }

// mustRead returns the contents of p.
func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// assertUnchanged checks that no update happened: the old binary and unit,
// no .previous, no systemd calls, no leftover temporary folder.
func (ut *updateTest) assertUnchanged() {
	t := ut.t
	t.Helper()
	if !bytes.Equal(mustRead(t, ut.bin), oldBinary) {
		t.Error("binary changed")
	}
	if !bytes.Equal(mustRead(t, ut.unit), oldUnit) {
		t.Error("unit changed")
	}
	if _, err := os.Stat(ut.bin + ".previous"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s.previous exists (err %v)", ut.bin, err)
	}
	if c := ut.sd.Calls(); c != "" {
		t.Errorf("systemd calls %q, want none", c)
	}
	ents, _ := os.ReadDir(filepath.Dir(ut.bin))
	if len(ents) != 1 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Errorf("binary folder holds %v, want only yomi-server", names)
	}
}

const stable110 = `{"stable": {"version": "1.1.0", "date": "2026-11-30"}, "prerelease": null}`

func TestUpdateRefusesDocker(t *testing.T) {
	for kind, want := range map[string]string{
		"docker":   "docker compose pull",
		"unraid":   "Docker tab",
		"synology": "Container Manager",
	} {
		ut := newUpdateTest(t, "1.0.0")
		ut.versions = stable110
		ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
		ut.env["YOMI_INSTALL"] = kind
		if code := ut.run(); code != 2 {
			t.Errorf("%s: exit %d, want 2", kind, code)
		}
		if !strings.Contains(ut.output(), want) {
			t.Errorf("%s: output %q does not mention %q", kind, ut.output(), want)
		}
		ut.assertUnchanged()
	}
}

func TestUpdateRefusesWithoutRoot(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
	ut.u.isRoot = func() bool { return false }
	if code := ut.run(); code != 2 || !strings.Contains(ut.output(), "sudo yomi-server update") {
		t.Fatalf("exit %d, output %q: want 2 and the sudo command", code, ut.output())
	}
	ut.assertUnchanged()
}

func TestUpdateCheckExitCodes(t *testing.T) {
	cases := []struct {
		current, versions string
		want              int
	}{
		{"1.0.0", stable110, 0},
		{"1.1.0", stable110, 1},
		{"1.2.0", stable110, 1},
		{"1.0.0", `{"stable": null, "prerelease": {"version": "1.1.0-rc.1"}}`, 1},
		{"1.0.0", "", 2},         // versions.json unreachable
		{"1.0.0", "not json", 2}, // malformed
	}
	for _, c := range cases {
		ut := newUpdateTest(t, c.current)
		ut.versions = c.versions
		if code := ut.run("--check"); code != c.want {
			t.Errorf("--check on %s with %q: exit %d, want %d", c.current, c.versions, code, c.want)
		}
		if c.want == 0 && !strings.Contains(ut.output(), "1.1.0") {
			t.Errorf("--check output %q does not name 1.1.0", ut.output())
		}
		ut.assertUnchanged()
	}
}

func TestUpdateUpToDate(t *testing.T) {
	ut := newUpdateTest(t, "1.1.0")
	ut.versions = stable110
	if code := ut.run(); code != 0 || !strings.Contains(ut.output(), "up to date") {
		t.Fatalf("exit %d, output %q: want 0 and \"up to date\"", code, ut.output())
	}
	ut.assertUnchanged()
}

func TestUpdateRefusesDevBuild(t *testing.T) {
	ut := newUpdateTest(t, "dev")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
	if code := ut.run(); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	ut.assertUnchanged()
}

func TestUpdateReplacesBinaryAndRestarts(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary, "yomi-server.service": newUnit, "SCHEMA_VERSION": []byte("18\n")})
	if code := ut.run(); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if got := mustRead(t, ut.bin); !bytes.Equal(got, newBinary) {
		t.Errorf("binary = %q, want the new one", got)
	}
	if fi, _ := os.Stat(ut.bin); fi.Mode().Perm() != 0o755 {
		t.Errorf("binary mode %v, want 0755", fi.Mode().Perm())
	}
	if got := mustRead(t, ut.bin+".previous"); !bytes.Equal(got, oldBinary) {
		t.Errorf("binary.previous = %q, want the old one", got)
	}
	if got := mustRead(t, ut.unit); !bytes.Equal(got, newUnit) {
		t.Errorf("unit = %q, want the new one", got)
	}
	if got, want := ut.sd.Calls(), "daemon-reload,restart"; got != want {
		t.Errorf("systemd calls %q, want %q", got, want)
	}
	if !strings.Contains(ut.output(), "1.1.0") {
		t.Errorf("output %q does not name 1.1.0", ut.output())
	}
	ents, _ := os.ReadDir(filepath.Dir(ut.bin))
	if len(ents) != 2 {
		t.Errorf("binary folder holds %d entries, want yomi-server and yomi-server.previous", len(ents))
	}
}

func TestUpdateSameUnitNoDaemonReload(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary, "yomi-server.service": oldUnit})
	if code := ut.run(); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if got := ut.sd.Calls(); got != "restart" {
		t.Errorf("systemd calls %q, want only restart", got)
	}
}

func TestUpdateRefusesBadRelease(t *testing.T) {
	cases := map[string]func(ut *updateTest){
		"no keys": func(ut *updateTest) { ut.u.keys = nil },
		"key not built in": func(ut *updateTest) {
			other, _, _ := ed25519.GenerateKey(rand.Reader)
			ut.u.keys = []string{base64.StdEncoding.EncodeToString(other)}
		},
		"wrong signature": func(ut *updateTest) {
			r := ut.releases["1.1.0"]
			r.sig = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(ut.priv, []byte("other"))))
			ut.releases["1.1.0"] = r
		},
		"no signature": func(ut *updateTest) {
			r := ut.releases["1.1.0"]
			r.sig = nil
			ut.releases["1.1.0"] = r
		},
		"tampered tarball": func(ut *updateTest) {
			r := ut.releases["1.1.0"]
			r.tarball = append(bytes.Clone(r.tarball), 0)
			ut.releases["1.1.0"] = r
		},
		"tampered sums": func(ut *updateTest) {
			r := ut.releases["1.1.0"]
			other := makeRelease(ut.t, ut.priv, "1.1.0", map[string][]byte{"yomi-server": []byte("\x7fELF evil")})
			r.tarball = other.tarball
			r.sums = other.sums // signature is still over the old SHA256SUMS
			ut.releases["1.1.0"] = r
		},
		"no binary in tarball": func(ut *updateTest) {
			ut.addRelease("1.1.0", map[string][]byte{"README.txt": []byte("hi")})
		},
		"not a Linux binary": func(ut *updateTest) {
			ut.addRelease("1.1.0", map[string][]byte{"yomi-server": []byte("#!/bin/sh\nrm -rf /\n")})
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			ut := newUpdateTest(t, "1.0.0")
			ut.versions = stable110
			ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary, "yomi-server.service": newUnit})
			spoil(ut)
			if code := ut.run(); code != 2 {
				t.Errorf("exit %d, want 2", code)
			}
			if name == "no keys" && !strings.Contains(ut.output(), "this build cannot verify updates") {
				t.Errorf("output %q: want \"this build cannot verify updates\"", ut.output())
			}
			ut.assertUnchanged()
		})
	}
}

// makeDB creates a migrated database at the latest schema in dir.
func makeDB(t *testing.T, path string) {
	t.Helper()
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO settings (key, value) VALUES ('marker', 'current')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
}

// makeDBAt creates a database at path whose schema version is schema.
func makeDBAt(t *testing.T, path string, schema int, marker string) {
	t.Helper()
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO settings (key, value) VALUES ('marker', ?)`, marker); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE schema_version SET version = ?`, schema); err != nil {
		t.Fatal(err)
	}
	d.Close()
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
}

// fileOwner returns the uid and gid of p.
func fileOwner(t *testing.T, p string) [2]int {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return [2]int{int(st.Uid), int(st.Gid)}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	if err := os.WriteFile(to, mustRead(t, from), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRollsBackAndRestoresBackup(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary, "yomi-server.service": newUnit, "SCHEMA_VERSION": []byte("99\n")})
	makeDB(t, ut.dbPath())
	owner := fileOwner(t, ut.dbPath())
	latest := db.LatestVersion()
	// An older backup that must not be chosen.
	older := filepath.Join(ut.backups(), fmt.Sprintf("yomi-v%d-20261101T000000Z.db", latest-1))
	os.WriteFile(older, []byte("older backup"), 0o600)

	var backup string
	ut.sd.onRestart = func(n int) error {
		if n != 1 {
			return nil
		}
		// The new binary backs the database up, migrates it and crashes.
		if !bytes.Equal(mustRead(t, ut.bin), newBinary) {
			t.Error("first restart did not run the new binary")
		}
		backup = filepath.Join(ut.backups(), fmt.Sprintf("yomi-v%d-%s.db", latest, ut.clock.UTC().Format("20060102T150405Z")))
		copyFile(t, ut.dbPath(), backup)
		os.WriteFile(ut.dbPath(), []byte("migrated by the new version"), 0o600)
		os.WriteFile(ut.dbPath()+"-wal", []byte("wal"), 0o600)
		os.WriteFile(ut.dbPath()+"-shm", []byte("shm"), 0o600)
		return nil
	}
	ut.sd.state = func() (string, int, error) {
		if ut.sd.restarts == 1 {
			return "failed", 0, nil
		}
		return "active", 0, nil
	}
	ut.healthy = func() error {
		if ut.sd.restarts >= 2 {
			return nil // the old version is back up
		}
		return errors.New("connection refused")
	}

	if code := ut.run(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if got := mustRead(t, ut.bin); !bytes.Equal(got, oldBinary) {
		t.Errorf("binary = %q, want the old one back", got)
	}
	if got := mustRead(t, ut.unit); !bytes.Equal(got, oldUnit) {
		t.Errorf("unit = %q, want the old one back", got)
	}
	if got, want := mustRead(t, ut.dbPath()), mustRead(t, backup); !bytes.Equal(got, want) {
		t.Error("database is not the backup made by the new version's start")
	}
	if fi, _ := os.Stat(ut.dbPath()); fi.Mode().Perm() != 0o600 {
		t.Errorf("database mode %v, want 0600", fi.Mode().Perm())
	}
	for _, s := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(ut.dbPath() + s); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stale yomi.db%s still there (err %v)", s, err)
		}
	}
	if len(ut.chowned) == 0 || ut.owner != owner {
		t.Errorf("restored database chowned %v to %v, want the owner %v of the replaced database", ut.chowned, ut.owner, owner)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Errorf("backup itself removed: %v", err)
	}
	if got, want := ut.sd.Calls(), "daemon-reload,restart,stop,daemon-reload,restart"; got != want {
		t.Errorf("systemd calls %q, want %q", got, want)
	}
	if out := ut.output(); !strings.Contains(out, backup) || !strings.Contains(out, "1.0.0") {
		t.Errorf("output %q should name the restored backup and the version put back", out)
	}
}

func TestUpdateRollsBackOnRestarts(t *testing.T) {
	// No migration: the new version crashes and systemd restarts it.
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
	makeDB(t, ut.dbPath())
	before := mustRead(t, ut.dbPath())
	polls := 0
	ut.sd.state = func() (string, int, error) {
		polls++
		if ut.sd.restarts == 1 && polls > 2 {
			return "activating", 3, nil
		}
		return "activating", 2, nil // NRestarts from before this start
	}
	ut.healthy = func() error {
		if ut.sd.restarts >= 2 {
			return nil
		}
		return errors.New("connection refused")
	}
	if code := ut.run(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if got := mustRead(t, ut.bin); !bytes.Equal(got, oldBinary) {
		t.Errorf("binary = %q, want the old one back", got)
	}
	if got := mustRead(t, ut.dbPath()); !bytes.Equal(got, before) {
		t.Error("database changed although no backup was made")
	}
	if len(ut.chowned) != 0 {
		t.Errorf("chown %v, want none", ut.chowned)
	}
}

func TestUpdateSlowStartLeavesItRunning(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
	ut.sd.state = func() (string, int, error) { return "activating", 0, nil }
	ut.healthy = func() error { return errors.New("connection refused") }
	start := ut.clock
	if code := ut.run(); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if waited := ut.clock.Sub(start); waited < 10*time.Minute || waited > 11*time.Minute {
		t.Errorf("waited %v, want 10 minutes", waited)
	}
	if got := mustRead(t, ut.bin); !bytes.Equal(got, newBinary) {
		t.Errorf("binary = %q, want the new one left in place", got)
	}
	if got := ut.sd.Calls(); got != "restart" {
		t.Errorf("systemd calls %q, want only restart", got)
	}
	if !strings.Contains(ut.output(), "still starting") {
		t.Errorf("output %q: want \"still starting\"", ut.output())
	}
}

func TestUpdateOlderNeedsRestoreBackup(t *testing.T) {
	setup := func(t *testing.T) (*updateTest, string) {
		ut := newUpdateTest(t, "1.1.0")
		ut.versions = stable110
		makeDB(t, ut.dbPath())
		latest := db.LatestVersion()
		ut.addRelease("1.0.0", map[string][]byte{"yomi-server": newBinary, "SCHEMA_VERSION": []byte(strconv.Itoa(latest-1) + "\n")})
		match := filepath.Join(ut.backups(), fmt.Sprintf("yomi-v%d-20261120T100000Z.db", latest-1))
		makeDBAt(t, match, latest-1, "backup from before 1.1.0")
		// Newer, but from the current schema: 1.0.0 cannot open it.
		makeDBAt(t, filepath.Join(ut.backups(), fmt.Sprintf("yomi-v%d-20261125T100000Z.db", latest)), latest, "too new")
		return ut, match
	}

	t.Run("refuses without --restore-backup", func(t *testing.T) {
		ut, match := setup(t)
		before := mustRead(t, ut.dbPath())
		if code := ut.run("--version", "1.0.0"); code != 2 {
			t.Fatalf("exit %d, want 2", code)
		}
		if !strings.Contains(ut.output(), match) || !strings.Contains(ut.output(), "--restore-backup") {
			t.Errorf("output %q should name %s and --restore-backup", ut.output(), match)
		}
		ut.assertUnchanged()
		if !bytes.Equal(mustRead(t, ut.dbPath()), before) {
			t.Error("database changed")
		}
	})

	t.Run("no typed yes", func(t *testing.T) {
		ut, _ := setup(t)
		ut.u.stdin = strings.NewReader("y\n")
		if code := ut.run("--version", "1.0.0", "--restore-backup"); code != 2 {
			t.Fatalf("exit %d, want 2", code)
		}
		ut.assertUnchanged()
	})

	t.Run("no SCHEMA_VERSION", func(t *testing.T) {
		ut, _ := setup(t)
		ut.addRelease("1.0.0", map[string][]byte{"yomi-server": newBinary})
		if code := ut.run("--version", "1.0.0", "--restore-backup", "--yes"); code != 2 {
			t.Fatalf("exit %d, want 2", code)
		}
		ut.assertUnchanged()
	})

	for _, how := range []string{"typed yes", "--yes"} {
		t.Run(how, func(t *testing.T) {
			ut, match := setup(t)
			current := mustRead(t, ut.dbPath())
			args := []string{"--version", "v1.0.0", "--restore-backup"}
			if how == "--yes" {
				args = append(args, "--yes")
			} else {
				ut.u.stdin = strings.NewReader("yes\n")
			}
			if code := ut.run(args...); code != 0 {
				t.Fatalf("exit %d, want 0", code)
			}
			if !strings.Contains(ut.output(), "lost") {
				t.Errorf("output %q should say that changes since the backup are lost", ut.output())
			}
			if got := mustRead(t, ut.bin); !bytes.Equal(got, newBinary) {
				t.Errorf("binary = %q, want 1.0.0's", got)
			}
			if got := mustRead(t, ut.dbPath()); !bytes.Equal(got, mustRead(t, match)) {
				t.Errorf("database = %q, want the matching backup", got)
			}
			if len(ut.chowned) == 0 {
				t.Error("restored database not given to the service user")
			}
			if got, want := ut.sd.Calls(), "stop,restart"; got != want {
				t.Errorf("systemd calls %q, want %q", got, want)
			}
			// The replaced database is kept, not deleted.
			kept, _ := filepath.Glob(filepath.Join(ut.config, "yomi-before-restore-*.db"))
			if len(kept) != 1 || !bytes.Equal(mustRead(t, kept[0]), current) {
				t.Errorf("kept databases %v, want one with the replaced contents", kept)
			}
		})
	}

	t.Run("rollback puts the newer database back", func(t *testing.T) {
		ut, _ := setup(t)
		current := mustRead(t, ut.dbPath())
		ut.sd.state = func() (string, int, error) {
			if ut.sd.restarts == 1 {
				return "failed", 0, nil
			}
			return "active", 0, nil
		}
		ut.healthy = func() error {
			if ut.sd.restarts >= 2 {
				return nil
			}
			return errors.New("refused")
		}
		if code := ut.run("--version", "1.0.0", "--restore-backup", "--yes"); code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
		if got := mustRead(t, ut.bin); !bytes.Equal(got, oldBinary) {
			t.Errorf("binary = %q, want the old one back", got)
		}
		if !bytes.Equal(mustRead(t, ut.dbPath()), current) {
			t.Error("database is not the one from before the restore")
		}
	})
}

func TestUpdateOlderSameSchema(t *testing.T) {
	// An older version that knows the current schema needs no restore.
	ut := newUpdateTest(t, "1.1.0")
	ut.versions = stable110
	makeDB(t, ut.dbPath())
	ut.addRelease("1.0.0", map[string][]byte{"yomi-server": newBinary, "SCHEMA_VERSION": []byte(strconv.Itoa(db.LatestVersion()))})
	if code := ut.run("--version", "1.0.0"); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if got := ut.sd.Calls(); got != "restart" {
		t.Errorf("systemd calls %q, want only restart", got)
	}
}

func TestReadEnvFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "yomi.env")
	os.WriteFile(p, []byte("# comment\n\n  YOMI_PORT = 9000\nYOMI_CONFIG_DIR=\"/srv/yomi config\"\nYOMI_X='q'\nnot a line\n"), 0o600)
	env, err := readEnvFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if env["YOMI_PORT"] != "9000" || env["YOMI_CONFIG_DIR"] != "/srv/yomi config" || env["YOMI_X"] != "q" || len(env) != 3 {
		t.Errorf("readEnvFile = %v", env)
	}
	if env, err := readEnvFile(filepath.Join(t.TempDir(), "missing")); err != nil || len(env) != 0 {
		t.Errorf("missing file: %v, %v; want empty, nil", env, err)
	}
}

func TestUpdateRestoreRefusesBadBackup(t *testing.T) {
	cases := map[string]func(t *testing.T, match string){
		// The config folder belongs to the service user: a symlink there
		// must not make root copy another file.
		"symlink": func(t *testing.T, match string) {
			target := filepath.Join(t.TempDir(), "elsewhere.db")
			makeDBAt(t, target, db.LatestVersion()-1, "elsewhere")
			os.Remove(match)
			if err := os.Symlink(target, match); err != nil {
				t.Fatal(err)
			}
		},
		// Named v<latest-1> but holding the current schema.
		"schema too new": func(t *testing.T, match string) {
			os.Remove(match)
			makeDBAt(t, match, db.LatestVersion(), "lies about its version")
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			ut := newUpdateTest(t, "1.1.0")
			ut.versions = stable110
			makeDB(t, ut.dbPath())
			latest := db.LatestVersion()
			ut.addRelease("1.0.0", map[string][]byte{"yomi-server": newBinary, "SCHEMA_VERSION": []byte(strconv.Itoa(latest - 1))})
			match := filepath.Join(ut.backups(), fmt.Sprintf("yomi-v%d-20261120T100000Z.db", latest-1))
			makeDBAt(t, match, latest-1, "backup")
			spoil(t, match)
			before := mustRead(t, ut.dbPath())
			if code := ut.run("--version", "1.0.0", "--restore-backup", "--yes"); code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			ut.assertUnchanged()
			if !bytes.Equal(mustRead(t, ut.dbPath()), before) {
				t.Error("database changed")
			}
		})
	}
}

// failingUpdate sets up an update to 1.1.0 whose start migrates the
// database (after writing backup, unless backup is "") and fails.
func failingUpdate(t *testing.T, backup func(ut *updateTest) string) (*updateTest, *string) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
	makeDB(t, ut.dbPath())
	var made string
	ut.sd.onRestart = func(n int) error {
		if n == 1 {
			if backup != nil {
				made = backup(ut)
			}
			os.WriteFile(ut.dbPath(), []byte("migrated by the new version"), 0o600)
		}
		return nil
	}
	ut.sd.state = func() (string, int, error) {
		if ut.sd.restarts == 1 {
			return "failed", 0, nil
		}
		return "active", 0, nil
	}
	ut.healthy = func() error {
		if ut.sd.restarts >= 2 {
			return nil
		}
		return errors.New("refused")
	}
	return ut, &made
}

func goodBackup(ut *updateTest) string {
	b := filepath.Join(ut.backups(), fmt.Sprintf("yomi-v%d-20261201T100000Z.db", db.LatestVersion()))
	copyFile(ut.t, ut.dbPath(), b)
	return b
}

func TestUpdateRollbackStopFails(t *testing.T) {
	ut, backup := failingUpdate(t, goodBackup)
	ut.sd.stopErr = errors.New("systemctl stop: timeout")
	if code := ut.run(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if got := mustRead(t, ut.dbPath()); string(got) != "migrated by the new version" {
		t.Error("database replaced although the service may still be running")
	}
	if len(ut.chowned) != 0 {
		t.Errorf("chown %v, want none", ut.chowned)
	}
	if out := ut.output(); !strings.Contains(out, "database not restored") || !strings.Contains(out, *backup) {
		t.Errorf("output %q should say the database was not restored and name %s", out, *backup)
	}
}

func TestUpdateRollbackAfterCancel(t *testing.T) {
	// Ctrl-C (or SIGTERM) while the new version starts: the rollback must
	// still stop the service and work.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ut, backup := failingUpdate(t, func(ut *updateTest) string {
		cancel()
		return goodBackup(ut)
	})
	if code := ut.runCtx(ctx); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if got, want := ut.sd.Calls(), "restart,stop,restart"; got != want {
		t.Errorf("systemd calls %q, want %q", got, want)
	}
	if got := mustRead(t, ut.bin); !bytes.Equal(got, oldBinary) {
		t.Errorf("binary = %q, want the old one back", got)
	}
	if !bytes.Equal(mustRead(t, ut.dbPath()), mustRead(t, *backup)) {
		t.Error("database is not the backup")
	}
}

func TestUpdateRollbackWithoutBackup(t *testing.T) {
	cases := map[string]func(ut *updateTest) string{
		"none": nil,
		"symlink": func(ut *updateTest) string {
			target := filepath.Join(ut.t.TempDir(), "elsewhere.db")
			copyFile(ut.t, ut.dbPath(), target)
			b := filepath.Join(ut.backups(), fmt.Sprintf("yomi-v%d-20261201T100000Z.db", db.LatestVersion()))
			os.Symlink(target, b)
			return b
		},
	}
	for name, backup := range cases {
		t.Run(name, func(t *testing.T) {
			ut, _ := failingUpdate(t, backup)
			if code := ut.run(); code != 1 {
				t.Fatalf("exit %d, want 1", code)
			}
			if got := mustRead(t, ut.dbPath()); string(got) != "migrated by the new version" {
				t.Errorf("database = %q, want it left alone", got)
			}
			if len(ut.chowned) != 0 {
				t.Errorf("chown %v, want none", ut.chowned)
			}
			if out := ut.output(); !strings.Contains(out, "database not restored") || !strings.Contains(out, ut.backups()) {
				t.Errorf("output %q should say the database was not restored and point at %s", out, ut.backups())
			}
		})
	}
}

func TestUpdateCheckWithoutRoot(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.u.isRoot = func() bool { return false }
	if code := ut.run("--check"); code != 0 {
		t.Fatalf("--check as a normal user: exit %d, want 0", code)
	}
	ut.assertUnchanged()
}

// A normal user cannot read the 0640 yomi.env; --check still works with
// the process environment and the defaults.
func TestUpdateCheckUnreadableEnvFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.u.isRoot = func() bool { return false }
	if err := os.Chmod(ut.u.envFile, 0); err != nil {
		t.Fatal(err)
	}
	if code := ut.run("--check"); code != 0 || !strings.Contains(ut.output(), "1.1.0") {
		t.Fatalf("--check with an unreadable yomi.env: exit %d, output %q; want 0 and 1.1.0", code, ut.output())
	}
	// A real update still needs the file.
	if code := ut.run(); code != 2 || !strings.Contains(ut.output(), "Cannot read") {
		t.Fatalf("update with an unreadable yomi.env: exit %d, output %q; want 2 and Cannot read", code, ut.output())
	}
	ut.assertUnchanged()
}

const withPrerelease = `{"stable": {"version": "1.1.0", "date": "2026-11-30"}, "prerelease": {"version": "1.2.0-rc.2", "date": "2026-12-01"}}`

// A prerelease server is offered the newer prerelease; a stable one only stable.
func TestUpdateCheckFollowsChannel(t *testing.T) {
	cases := []struct {
		current, want string
		code          int
	}{
		{"1.0.0", "1.1.0", 0},
		{"1.2.0-rc.1", "1.2.0-rc.2", 0},
		{"1.1.0", "", 1},
		{"1.2.0-rc.2", "", 1},
	}
	for _, c := range cases {
		ut := newUpdateTest(t, c.current)
		ut.versions = withPrerelease
		code := ut.run("--check")
		if code != c.code {
			t.Errorf("--check on %s: exit %d, want %d", c.current, code, c.code)
		}
		if c.want != "" && !strings.Contains(ut.output(), "Yomi "+c.want+" is available") {
			t.Errorf("--check on %s: output %q does not offer %s", c.current, ut.output(), c.want)
		}
	}
}

func TestUpdatePrereleaseGetsNewerPrerelease(t *testing.T) {
	ut := newUpdateTest(t, "1.2.0-rc.1")
	ut.versions = withPrerelease
	ut.addRelease("1.2.0-rc.2", map[string][]byte{"yomi-server": newBinary})
	if code := ut.run(); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if !bytes.Equal(mustRead(t, ut.bin), newBinary) {
		t.Fatal("the prerelease was not installed")
	}
}

func TestUpdateStableIgnoresPrerelease(t *testing.T) {
	ut := newUpdateTest(t, "1.1.0")
	ut.versions = withPrerelease
	ut.addRelease("1.2.0-rc.2", map[string][]byte{"yomi-server": newBinary})
	if code := ut.run(); code != 0 || !strings.Contains(ut.output(), "up to date") {
		t.Fatalf("exit %d, output %q: want 0 and up to date", code, ut.output())
	}
	ut.assertUnchanged()
}

func TestUpdateRefusesWhileAnotherRuns(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
	held, err := selfupdate.Lock(ut.u.lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if code := ut.run(); code != 2 || !strings.Contains(ut.output(), "Another yomi-server update is running.") {
		t.Fatalf("exit %d, output %q: want 2 and the refusal", code, ut.output())
	}
	ut.assertUnchanged()
	// --check does not take the lock.
	if code := ut.run("--check"); code != 0 {
		t.Errorf("--check while locked: exit %d, want 0", code)
	}
	held.Unlock()
	if code := ut.run(); code != 0 {
		t.Errorf("after the lock is released: exit %d, want 0", code)
	}
}

func TestUpdateRestoreBackupNeedsVersion(t *testing.T) {
	ut := newUpdateTest(t, "1.0.0")
	ut.versions = stable110
	ut.addRelease("1.1.0", map[string][]byte{"yomi-server": newBinary})
	if code := ut.run("--restore-backup"); code != 2 || !strings.Contains(ut.output(), "--restore-backup needs --version <older version>") {
		t.Fatalf("exit %d, output %q: want 2 and the usage error", code, ut.output())
	}
	ut.assertUnchanged()
}
