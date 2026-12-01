package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/selfupdate"
	"github.com/yomiwatch/yomi-server/internal/updates"
)

// updater implements "yomi-server update". Everything it touches outside
// its arguments is a field, so tests run it against temporary folders, a
// fake GitHub and a fake systemd; newUpdater fills in the real ones.
type updater struct {
	version     string // the running version
	getenv      func(string) string
	envFile     string // /etc/yomi/yomi.env
	isRoot      func() bool
	executable  func() (string, error) // path of the installed binary
	unitPath    string                 // /etc/systemd/system/yomi-server.service
	lockPath    string                 // held by a running update
	client      *http.Client
	releaseBase string // .../releases/download/; v<version>/<file> is appended
	keys        []string
	arch        string
	systemd     selfupdate.Systemd
	healthy     func(ctx context.Context, port int) error
	chown       func(f *os.File, uid, gid int) error // f.Chown; a fake in tests
	now         func() time.Time
	sleep       func(ctx context.Context, d time.Duration) error
	wait, poll  time.Duration
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer
}

func newUpdater(version string) *updater {
	return &updater{
		version: version,
		getenv:  os.Getenv,
		envFile: "/etc/yomi/yomi.env",
		isRoot:  func() bool { return os.Geteuid() == 0 },
		executable: func() (string, error) {
			p, err := os.Executable()
			if err != nil {
				return "", err
			}
			return filepath.EvalSymlinks(p)
		},
		unitPath:    "/etc/systemd/system/yomi-server.service",
		lockPath:    "/run/yomi-server-update.lock",
		client:      &http.Client{Timeout: 15 * time.Minute},
		releaseBase: "https://github.com/yomiwatch/yomi-server/releases/download/",
		keys:        selfupdate.PublicKeys,
		arch:        runtime.GOARCH,
		systemd:     selfupdate.NewSystemctl(),
		healthy: func(_ context.Context, port int) error {
			return healthcheck("http://127.0.0.1:" + strconv.Itoa(port))
		},
		chown: func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) },
		now:   time.Now,
		sleep: func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		},
		wait:   10 * time.Minute,
		poll:   2 * time.Second,
		stdin:  os.Stdin,
		stdout: os.Stdout,
		stderr: os.Stderr,
	}
}

// Exit codes: 0 done (updated, up to date, or still starting); 1 the
// update was tried and rolled back (or --check: no newer version); 2
// refused or failed before anything changed.
const (
	exitOK      = 0
	exitFailed  = 1
	exitRefused = 2
)

// readEnvFile reads KEY=VALUE lines (the systemd EnvironmentFile format we
// ship): blank lines and # comments are skipped, one pair of surrounding
// quotes is taken off. A missing file gives an empty map.
func readEnvFile(p string) (map[string]string, error) {
	env := map[string]string{}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return env, nil
	}
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || strings.ContainsAny(k, " \t") {
			continue
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		env[k] = v
	}
	return env, nil
}

// otherInstall says how to update an install that is not the Linux binary.
var otherInstall = map[string]string{
	config.InstallDocker:   "Yomi runs in Docker here. Update it with: docker compose pull && docker compose up -d",
	config.InstallUnraid:   "On Unraid, update Yomi on the Docker tab: Check for updates, then Apply update.",
	config.InstallSynology: "On Synology, update Yomi in Container Manager: Project, Action, Build.",
}

func (u *updater) run(ctx context.Context, args []string) int {
	fset := flag.NewFlagSet("update", flag.ContinueOnError)
	fset.SetOutput(u.stderr)
	check := fset.Bool("check", false, "only say whether a newer version exists (exit 0: yes, 1: no)")
	want := fset.String("version", "", "install this version (also an older one, to go back)")
	restore := fset.Bool("restore-backup", false, "when the version cannot open the database: restore the matching backup")
	yes := fset.Bool("yes", false, "do not ask for confirmation")
	fset.Usage = func() {
		fmt.Fprintln(u.stderr, "Usage: sudo yomi-server update [--check] [--version V] [--restore-backup] [--yes]")
		fset.PrintDefaults()
	}
	if err := fset.Parse(args); err != nil {
		return exitRefused
	}
	if fset.NArg() != 0 {
		fset.Usage()
		return exitRefused
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(u.stderr, format+"\n", a...)
		return exitRefused
	}
	if *restore && strings.TrimSpace(*want) == "" {
		return fail("--restore-backup needs --version <older version>")
	}

	// The service's settings: yomi.env, as systemd gives it to the server.
	// --check needs no root, and a normal user cannot read the 0640 file:
	// it then goes on with the process environment and the defaults.
	fileEnv, err := readEnvFile(u.envFile)
	if err != nil && *check && errors.Is(err, fs.ErrPermission) {
		fileEnv, err = map[string]string{}, nil
	}
	if err != nil {
		return fail("Cannot read %s: %v", u.envFile, err)
	}
	cfg, err := config.Load(func(k string) string {
		if v, ok := fileEnv[k]; ok {
			return v
		}
		if v := u.getenv(k); v != "" {
			return v
		}
		if k == "YOMI_CONFIG_DIR" {
			return "/var/lib/yomi/config" // yomi.env.example
		}
		return ""
	})
	if err != nil {
		return fail("Invalid configuration: %v", err)
	}

	// 1. Only the Linux binary under systemd; root, except for --check.
	if cfg.Install != config.InstallLinux {
		return fail("yomi-server update only updates the Linux binary. %s", otherInstall[cfg.Install])
	}
	if _, err := updates.Compare(u.version, u.version); err != nil {
		return fail("This is a development build (%s); yomi-server update only updates a release.", u.version)
	}
	if u.arch != "amd64" && u.arch != "arm64" {
		return fail("There are no release builds for %s.", u.arch)
	}

	// 2. The target version.
	target := strings.TrimPrefix(strings.TrimSpace(*want), "v")
	if target == "" {
		v, err := u.fetchVersions(ctx, cfg.UpdateURL)
		if err != nil {
			return fail("Cannot read the published versions: %v", err)
		}
		// The newest release on this server's channel: a prerelease is
		// offered newer prereleases too, a stable release only stable ones.
		r := v.Newer(u.version)
		if r == nil {
			fmt.Fprintf(u.stdout, "Yomi %s is up to date.\n", u.version)
			if *check {
				return exitFailed
			}
			return exitOK
		}
		target = r.Version
	}
	cmp, err := updates.Compare(target, u.version)
	if err != nil {
		return fail("%q is not a version", target)
	}
	if *check {
		if cmp > 0 {
			fmt.Fprintf(u.stdout, "Yomi %s is available (this is %s). Update with: sudo yomi-server update\n", target, u.version)
			return exitOK
		}
		fmt.Fprintf(u.stdout, "Yomi %s is up to date.\n", u.version)
		return exitFailed
	}
	if cmp == 0 {
		fmt.Fprintf(u.stdout, "Yomi %s is up to date.\n", u.version)
		return exitOK
	}
	if !u.isRoot() {
		return fail("yomi-server update must run as root: sudo yomi-server update")
	}
	if len(u.keys) == 0 {
		return fail("%v. Install the new version by hand (see the README, \"Installing the Linux binary\").", selfupdate.ErrNoKeys)
	}

	// One update at a time: two would share the temporary names, and the
	// second one's .previous could be the first one's new binary.
	lock, err := selfupdate.Lock(u.lockPath)
	if errors.Is(err, selfupdate.ErrLocked) {
		return fail("Another yomi-server update is running.")
	}
	if err != nil {
		return fail("Cannot lock %s: %v", u.lockPath, err)
	}
	defer lock.Unlock()

	// 3. Download and check (in memory; the new binary is written next to
	// the old one only when it is installed).
	bin, err := u.executable()
	if err != nil {
		return fail("Cannot find the installed binary: %v", err)
	}
	fmt.Fprintf(u.stdout, "Downloading Yomi %s ...\n", target)
	rel, err := u.download(ctx, target)
	if err != nil {
		return fail("%v. Nothing was changed.", err)
	}

	// 4. Can the target open the database?
	dbPath := filepath.Join(cfg.ConfigDir, "yomi.db")
	backups := filepath.Join(cfg.ConfigDir, "backups")
	schemaBefore := 0 // 0: no database yet
	var owner [2]int  // uid, gid of the database: a restored one gets the same
	if _, err := os.Lstat(dbPath); err == nil {
		if owner[0], owner[1], err = selfupdate.Owner(dbPath); err != nil {
			return fail("Cannot use the database %s: %v. Nothing was changed.", dbPath, err)
		}
		if schemaBefore, err = db.SchemaVersion(dbPath); err != nil {
			return fail("Cannot read the database %s: %v. Nothing was changed.", dbPath, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fail("Cannot read the database %s: %v. Nothing was changed.", dbPath, err)
	}
	var restoreFrom string
	switch {
	case schemaBefore == 0:
	case rel.Schema == 0 && cmp < 0:
		return fail("The release of Yomi %s does not say which database version it needs, so it cannot be installed over a newer one safely. Nothing was changed.", target)
	case rel.Schema != 0 && rel.Schema < schemaBefore:
		backup := db.BackupFor(backups, rel.Schema)
		if backup == "" {
			return fail("Yomi %s cannot open this database (it was upgraded by a newer Yomi), and there is no backup in %s it can open. Nothing was changed.", target, backups)
		}
		if err := selfupdate.RegularFile(backup); err != nil {
			return fail("Cannot use the backup: %v. Nothing was changed.", err)
		}
		if v, err := db.SchemaVersion(backup); err != nil || v <= 0 || v > rel.Schema {
			return fail("The backup %s does not hold a database Yomi %s can open (schema %d, error %v). Nothing was changed.", backup, target, v, err)
		}
		if !*restore {
			return fail("Yomi %s cannot open this database: it was upgraded by a newer Yomi.\n"+
				"The backup it can open is %s.\n"+
				"To install %s and restore that backup (changes since then are lost):\n"+
				"  sudo yomi-server update --version %s --restore-backup\n"+
				"Nothing was changed.", target, backup, target, target)
		}
		fmt.Fprintf(u.stdout, "Installing Yomi %s restores the backup %s.\nEverything changed since that backup is lost (the current database is kept next to it).\n", target, backup)
		if !*yes {
			fmt.Fprint(u.stdout, "Type yes to continue: ")
			line, _ := bufio.NewReader(u.stdin).ReadString('\n')
			if strings.TrimSpace(line) != "yes" {
				return fail("Stopped. Nothing was changed.")
			}
		}
		restoreFrom = backup
	}

	// 5. Install and restart.
	return u.install(ctx, cfg, bin, target, rel, schemaBefore, owner, restoreFrom)
}

func (u *updater) fetchVersions(ctx context.Context, url string) (updates.Versions, error) {
	b, err := u.get(ctx, url, 1<<20)
	if err != nil {
		return updates.Versions{}, err
	}
	return updates.Parse(b)
}

// get fetches url with at most limit bytes.
func (u *updater) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "yomi-server/"+u.version)
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s: larger than %d bytes", url, limit)
	}
	return b, nil
}

// download fetches the release of version v for this architecture and
// checks it: the signature of SHA256SUMS, then the tarball's checksum.
func (u *updater) download(ctx context.Context, v string) (selfupdate.Release, error) {
	base := u.releaseBase + "v" + v + "/"
	dir := fmt.Sprintf("yomi-server_%s_linux_%s", v, u.arch)
	name := dir + ".tar.gz"
	sums, err := u.get(ctx, base+"SHA256SUMS", 1<<20)
	if err != nil {
		return selfupdate.Release{}, fmt.Errorf("download SHA256SUMS: %w", err)
	}
	sig, err := u.get(ctx, base+"SHA256SUMS.sig", 4<<10)
	if err != nil {
		return selfupdate.Release{}, fmt.Errorf("download SHA256SUMS.sig (a release without it cannot be checked): %w", err)
	}
	if err := selfupdate.Verify(sums, sig, u.keys); err != nil {
		return selfupdate.Release{}, err
	}
	tarball, err := u.get(ctx, base+name, 1<<30)
	if err != nil {
		return selfupdate.Release{}, fmt.Errorf("download %s: %w", name, err)
	}
	if err := selfupdate.Checksum(sums, name, tarball); err != nil {
		return selfupdate.Release{}, err
	}
	return selfupdate.ReadTarball(tarball, dir)
}

// install does steps 5 and 6: put the release in place, restart, wait, and
// roll everything back when the new version fails. From the first change
// on disk, systemctl runs without the caller's cancellation: Ctrl-C or
// SIGTERM must not leave a half-done update or rollback behind. Only the
// wait for a healthy start can be interrupted.
func (u *updater) install(ctx context.Context, cfg config.Config, bin, target string, rel selfupdate.Release, schemaBefore int, owner [2]int, restoreFrom string) int {
	sctx := context.WithoutCancel(ctx)
	out := func(format string, a ...any) { fmt.Fprintf(u.stdout, format+"\n", a...) }
	errOut := func(format string, a ...any) { fmt.Fprintf(u.stderr, format+"\n", a...) }
	dbPath := filepath.Join(cfg.ConfigDir, "yomi.db")
	backups := filepath.Join(cfg.ConfigDir, "backups")
	// The backups that exist now; one that appears later was made by the
	// start of the new version, before it migrated.
	had := map[string]bool{}
	for _, b := range db.Backups(backups) {
		had[b] = true
	}

	var (
		binDone     bool   // the new binary is in place
		unitChanged bool   // the unit was replaced
		aside       string // where the database before a restore went
	)
	// undo puts back what was changed so far and starts the old version.
	undo := func(why string) int {
		errOut("Yomi %s did not start: %s. Putting Yomi %s back.", target, why, u.version)
		ok := true
		stopped := true
		if err := u.systemd.Stop(sctx); err != nil {
			errOut("Stopping the service failed: %v", err)
			stopped, ok = false, false
		}
		if binDone {
			if err := selfupdate.RestoreBinary(bin); err != nil {
				errOut("%v", err)
				ok = false
			}
		}
		if unitChanged {
			if err := selfupdate.RestoreUnit(u.unitPath); err != nil {
				errOut("%v", err)
				ok = false
			} else if err := u.systemd.DaemonReload(sctx); err != nil {
				errOut("%v", err)
			}
		}
		// The database is only touched while the service is stopped: a
		// running (perhaps migrating) server would write into a file that
		// is replaced under it.
		switch {
		case aside != "" && !stopped:
			errOut("Rollback: database not put back, because the service did not stop. The database from before the restore is %s; put it back as %s with: sudo systemctl stop yomi-server", aside, dbPath)
		case aside != "":
			if err := selfupdate.MoveDB(aside, dbPath); err != nil {
				errOut("Putting the database back failed: %v. It is at %s.", err, aside)
				ok = false
			} else {
				out("Put the database from before the restore back.")
			}
		case schemaBefore > 0:
			b := u.newBackup(backups, had, schemaBefore)
			now, verr := db.SchemaVersion(dbPath)
			switch {
			case b == "" && verr == nil && now == schemaBefore:
				// Not migrated: nothing to restore.
			case b == "":
				errOut("Rollback: database not restored. Yomi %s may have changed it, and %s holds no backup from before the update. Yomi %s may refuse to start; see the docs, Updating, \"Restoring a backup\", for the backups in %s.", target, backups, u.version, backups)
				ok = false
			case !stopped:
				errOut("Rollback: database not restored, because the service did not stop. Restore the backup %s by hand: stop the service, copy it over %s, remove %s-wal and %s-shm.", b, dbPath, dbPath, dbPath)
			default:
				if err := selfupdate.RestoreDB(b, dbPath, owner[0], owner[1], u.chown); err != nil {
					errOut("Rollback: database not restored: %v. Restore the backup %s by hand.", err, b)
					ok = false
				} else {
					out("Restored the database backup %s made before Yomi %s changed it.", b, target)
				}
			}
		}
		if err := u.systemd.Restart(sctx); err != nil {
			errOut("Starting Yomi %s again failed: %v", u.version, err)
			ok = false
		} else {
			res, _ := u.waiter(cfg.Port).Wait(ctx)
			if res == selfupdate.Healthy {
				out("Yomi %s is running again.", u.version)
			} else {
				errOut("Yomi %s is not running yet; check: systemctl status yomi-server", u.version)
			}
		}
		if !ok {
			errOut("The rollback was not complete; see the messages above and: journalctl -u yomi-server")
		}
		errOut("The update to %s failed; see why with: journalctl -u yomi-server", target)
		return exitFailed
	}

	if restoreFrom != "" {
		if err := u.systemd.Stop(sctx); err != nil {
			errOut("Stopping the service failed: %v. Nothing was changed.", err)
			return exitRefused
		}
	}
	if err := selfupdate.InstallBinary(bin, rel.Binary); err != nil {
		errOut("%v", err)
		if restoreFrom != "" {
			u.systemd.Restart(sctx)
		}
		errOut("Nothing was changed.")
		return exitRefused
	}
	binDone = true
	changed, err := selfupdate.InstallUnit(u.unitPath, rel.Unit)
	if err != nil {
		return undo(err.Error())
	}
	unitChanged = changed
	if unitChanged {
		out("Updated %s (the old one is %s.previous).", u.unitPath, u.unitPath)
		if err := u.systemd.DaemonReload(sctx); err != nil {
			return undo(err.Error())
		}
	}
	if restoreFrom != "" {
		keep := filepath.Join(cfg.ConfigDir, "yomi-before-restore-"+u.now().UTC().Format("20060102T150405Z")+".db")
		if err := selfupdate.MoveDB(dbPath, keep); err != nil {
			return undo(err.Error()) // MoveDB left the database where it was
		}
		aside = keep
		if err := selfupdate.RestoreDB(restoreFrom, dbPath, owner[0], owner[1], u.chown); err != nil {
			return undo(err.Error())
		}
		out("Restored %s; the database it replaced is kept as %s.", restoreFrom, aside)
	}

	// 6. Restart and wait.
	out("Starting Yomi %s (a database upgrade can take a few minutes) ...", target)
	if err := u.systemd.Restart(sctx); err != nil {
		return undo(err.Error())
	}
	res, why := u.waiter(cfg.Port).Wait(ctx)
	switch res {
	case selfupdate.Healthy:
		out("Yomi %s is running. The previous binary is kept as %s.previous.", target, bin)
		return exitOK
	case selfupdate.Starting:
		if ctx.Err() != nil {
			out("Stopped waiting. Yomi %s is installed and left as it is; check it with: systemctl status yomi-server", target)
		} else {
			out("Yomi %s is still starting after %v; it is left running. Check it with: systemctl status yomi-server", target, u.wait)
		}
		return exitOK
	default:
		return undo(why)
	}
}

// newBackup returns the newest backup in dir that was not in had and holds
// schema version schema (made by the new version before it migrated), ""
// when there is none.
func (u *updater) newBackup(dir string, had map[string]bool, schema int) string {
	all := db.Backups(dir)
	for i := len(all) - 1; i >= 0; i-- {
		if had[all[i]] {
			continue
		}
		if err := selfupdate.RegularFile(all[i]); err != nil {
			fmt.Fprintf(u.stderr, "Skipping backup: %v.\n", err)
			continue
		}
		if v, err := db.SchemaVersion(all[i]); err == nil && v == schema {
			return all[i]
		}
		fmt.Fprintf(u.stderr, "Skipping %s: it does not hold the database from before the update.\n", all[i])
	}
	return ""
}

func (u *updater) waiter(port int) selfupdate.Waiter {
	return selfupdate.Waiter{
		Systemd: u.systemd,
		Healthy: func(ctx context.Context) error { return u.healthy(ctx, port) },
		Now:     u.now,
		Sleep:   u.sleep,
		Limit:   u.wait,
		Poll:    u.poll,
	}
}
