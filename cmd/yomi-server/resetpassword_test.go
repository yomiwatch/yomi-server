package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/accounts"
	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/users"
)

func resetEnv(dir string, extra map[string]string) func(string) string {
	return func(k string) string {
		if k == "YOMI_CONFIG_DIR" {
			return dir
		}
		return extra[k]
	}
}

// seedUsers creates the users names in household 1 (the first one a
// server administrator when admin) with the password "old-password-1".
func seedUsers(t *testing.T, dir string, admin bool, names ...string) {
	t.Helper()
	old := accounts.PasswordIterations
	accounts.PasswordIterations = 1000
	t.Cleanup(func() { accounts.PasswordIterations = old })
	d, err := db.Open(filepath.Join(dir, "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	s := users.New(d, nil)
	for i, n := range names {
		if i == 0 && admin {
			if _, err := s.CreateFirstAdmin(ctx, n, "old-password-1", 1, users.FirstProfile{}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		_, tok, err := s.CreateInvitation(ctx, users.NewInvitation{HouseholdID: 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AcceptInvitation(ctx, tok, n, "old-password-1"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResetPasswordPrintsNewPassword(t *testing.T) {
	dir := t.TempDir()
	seedUsers(t, dir, true, "jesse", "anna")
	// Any user, not only an administrator.
	for _, name := range []string{"Jesse", "anna"} {
		var out, errOut bytes.Buffer
		code := runResetPassword(context.Background(), []string{name}, resetEnv(dir, map[string]string{"YOMI_ADVERTISE_IP": "192.168.1.5"}), &out, &errOut)
		if code != 0 {
			t.Fatalf("code = %d, stderr %q", code, errOut.String())
		}
		lower := strings.ToLower(name)
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		prefix := "New temporary password for " + lower + ": "
		if errOut.Len() != 0 {
			t.Errorf("stderr = %q", errOut.String())
		}
		if len(lines) != 3 || !strings.HasPrefix(lines[0], prefix) {
			t.Fatalf("stdout = %q", out.String())
		}
		if n := strings.Count(out.String(), pwWord(lines[0])); n != 1 {
			t.Errorf("password appears on %d lines", n)
		}
		if want := "Sign in at http://192.168.1.5:8098/web/login and choose your own password."; lines[1] != want {
			t.Errorf("line 2 = %q, want %q", lines[1], want)
		}
		if !strings.Contains(lines[2], "wait 15 minutes or restart the container") {
			t.Errorf("line 3 = %q", lines[2])
		}
		pw := strings.TrimPrefix(lines[0], prefix)

		d, err := db.Open(filepath.Join(dir, "yomi.db"))
		if err != nil {
			t.Fatal(err)
		}
		u, err := users.New(d, nil).AuthenticateFrom(context.Background(), "test", lower, pw)
		d.Close()
		if err != nil {
			t.Fatalf("temporary password does not authenticate: %v", err)
		}
		if !u.MustChangePassword {
			t.Error("must change password not set")
		}
	}
}

func TestResetPasswordUnknownUser(t *testing.T) {
	dir := t.TempDir()
	seedUsers(t, dir, true, "jesse", "anna")
	for _, name := range []string{"bob", "Not Valid!"} {
		var out, errOut bytes.Buffer
		code := runResetPassword(context.Background(), []string{name}, resetEnv(dir, nil), &out, &errOut)
		want := `No user "` + name + `".`
		if code != 1 || strings.TrimSpace(errOut.String()) != want || out.Len() != 0 {
			t.Errorf("%q: code %d, stderr %q, stdout %q", name, code, errOut.String(), out.String())
		}
	}
}

func TestResetPasswordNoAdmins(t *testing.T) {
	dir := t.TempDir()
	// Users, but none with the administrator right: the server is not set up.
	seedUsers(t, dir, false, "jesse")
	var out, errOut bytes.Buffer
	code := runResetPassword(context.Background(), []string{"jesse"}, resetEnv(dir, nil), &out, &errOut)
	want := "No administrator exists yet. Open http://<server-ip>:8098/admin/ to set up the server."
	if code != 1 || strings.TrimSpace(errOut.String()) != want {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
	errOut.Reset()
	code = runResetPassword(context.Background(), []string{"jesse"}, resetEnv(dir, map[string]string{"YOMI_ADVERTISE_IP": "192.168.1.5"}), &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "http://192.168.1.5:8098/admin/") {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}

func TestResetPasswordUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	for _, args := range [][]string{nil, {"a", "b"}} {
		out.Reset()
		errOut.Reset()
		code := runResetPassword(context.Background(), args, resetEnv(t.TempDir(), nil), &out, &errOut)
		if code != 2 || strings.TrimSpace(errOut.String()) != "Usage: yomi-server reset-password <username>" {
			t.Errorf("%v: code %d, stderr %q", args, code, errOut.String())
		}
	}
}

func TestResetPasswordMissingDatabase(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	code := runResetPassword(context.Background(), []string{"jesse"}, resetEnv(dir, nil), &out, &errOut)
	want := "No database at " + filepath.Join(dir, "yomi.db") + ". Is YOMI_CONFIG_DIR right?"
	if code != 1 || strings.TrimSpace(errOut.String()) != want {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("files created: %v", entries)
	}
}

func TestDropToFileOwnerNonRootIsNoop(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("only the non-root path is tested")
	}
	if err := dropToFileOwner(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Fatal(err)
	}
}

// pwWord returns the password from the first output line.
func pwWord(line string) string {
	return line[strings.LastIndex(line, " ")+1:]
}
