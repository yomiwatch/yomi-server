package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/admins"
	"github.com/yomiwatch/yomi-server/internal/db"
)

func resetEnv(dir string, extra map[string]string) func(string) string {
	return func(k string) string {
		if k == "YOMI_CONFIG_DIR" {
			return dir
		}
		return extra[k]
	}
}

func seedAdmins(t *testing.T, dir string, names ...string) {
	t.Helper()
	old := admins.PasswordIterations
	admins.PasswordIterations = 1000
	t.Cleanup(func() { admins.PasswordIterations = old })
	d, err := db.Open(filepath.Join(dir, "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := admins.New(d, nil)
	for _, n := range names {
		if _, err := s.Create(context.Background(), n, "old-password-1", false); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResetPasswordPrintsNewPassword(t *testing.T) {
	dir := t.TempDir()
	seedAdmins(t, dir, "jesse", "anna")
	var out, errOut bytes.Buffer
	code := runResetPassword(context.Background(), []string{"Jesse"}, resetEnv(dir, nil), &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr %q", code, errOut.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	const prefix = "New temporary password for jesse: "
	if len(lines) < 3 || !strings.HasPrefix(lines[0], prefix) {
		t.Fatalf("stdout = %q", out.String())
	}
	if lines[1] != "Sign in and choose your own password." {
		t.Errorf("line 2 = %q", lines[1])
	}
	if !strings.Contains(lines[2], "wait 15 minutes or restart the container") {
		t.Errorf("line 3 = %q", lines[2])
	}
	pw := strings.TrimPrefix(lines[0], prefix)

	d, err := db.Open(filepath.Join(dir, "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	a, err := admins.New(d, nil).Authenticate(context.Background(), "jesse", pw)
	if err != nil {
		t.Fatalf("temporary password does not authenticate: %v", err)
	}
	if !a.MustChangePassword {
		t.Error("must change password not set")
	}
}

func TestResetPasswordUnknownUser(t *testing.T) {
	dir := t.TempDir()
	seedAdmins(t, dir, "jesse", "anna")
	for _, name := range []string{"bob", "Not Valid!"} {
		var out, errOut bytes.Buffer
		code := runResetPassword(context.Background(), []string{name}, resetEnv(dir, nil), &out, &errOut)
		first := strings.SplitN(errOut.String(), "\n", 2)[0]
		want := `No administrator "` + name + `". Administrators: anna, jesse`
		if code != 1 || first != want || out.Len() != 0 {
			t.Errorf("%q: code %d, stderr %q, stdout %q", name, code, errOut.String(), out.String())
		}
	}
}

func TestResetPasswordNoAdmins(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	code := runResetPassword(context.Background(), []string{"jesse"}, resetEnv(dir, nil), &out, &errOut)
	want := "No administrator exists yet. Open http://<server-ip>:8096/admin to set up the server."
	if code != 1 || strings.TrimSpace(errOut.String()) != want {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
	errOut.Reset()
	code = runResetPassword(context.Background(), []string{"jesse"}, resetEnv(dir, map[string]string{"YOMI_ADVERTISE_IP": "192.168.1.5"}), &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "http://192.168.1.5:8096/admin") {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}

func TestResetPasswordUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runResetPassword(context.Background(), nil, resetEnv(t.TempDir(), nil), &out, &errOut)
	if code != 2 || strings.TrimSpace(errOut.String()) != "Usage: yomi-server reset-password <username>" {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}
