package selfupdate

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSystemctl(t *testing.T) {
	var got []string
	out := "NRestarts=4\nActiveState=activating\n"
	s := &Systemctl{Unit: "yomi-server", Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, name+" "+strings.Join(args, " "))
		return []byte(out), nil
	}}
	ctx := context.Background()
	s.Restart(ctx)
	s.Stop(ctx)
	s.DaemonReload(ctx)
	active, n, err := s.State(ctx)
	if err != nil || active != "activating" || n != 4 {
		t.Fatalf("State = %q, %d, %v; want activating, 4", active, n, err)
	}
	want := []string{
		"systemctl restart yomi-server",
		"systemctl stop yomi-server",
		"systemctl daemon-reload",
		"systemctl show yomi-server -p ActiveState,NRestarts",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("commands %q, want %q", got, want)
	}

	out = "ActiveState=active\n"
	if _, _, err := s.State(ctx); err == nil {
		t.Error("State without NRestarts: want an error")
	}
	s.Run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Failed"), errors.New("exit status 1")
	}
	if err := s.Restart(ctx); err == nil || !strings.Contains(err.Error(), "Failed") {
		t.Errorf("Restart error = %v, want the command output in it", err)
	}
}
