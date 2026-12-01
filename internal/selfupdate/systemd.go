package selfupdate

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Systemd controls the service: the real one is Systemctl, tests use a fake.
type Systemd interface {
	Restart(ctx context.Context) error
	Stop(ctx context.Context) error
	DaemonReload(ctx context.Context) error
	// State returns the unit's ActiveState and NRestarts (how often systemd
	// restarted it after a crash).
	State(ctx context.Context) (active string, restarts int, err error)
}

// Runner runs a command and returns its combined output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner runs the command for real.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// Systemctl is Systemd through the systemctl command.
type Systemctl struct {
	Unit string
	Run  Runner
}

// NewSystemctl controls the yomi-server unit with the real systemctl.
func NewSystemctl() *Systemctl { return &Systemctl{Unit: "yomi-server", Run: ExecRunner} }

func (s *Systemctl) systemctl(ctx context.Context, args ...string) ([]byte, error) {
	out, err := s.Run(ctx, "systemctl", args...)
	if err != nil {
		return out, fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func (s *Systemctl) Restart(ctx context.Context) error {
	_, err := s.systemctl(ctx, "restart", s.Unit)
	return err
}

func (s *Systemctl) Stop(ctx context.Context) error {
	_, err := s.systemctl(ctx, "stop", s.Unit)
	return err
}

func (s *Systemctl) DaemonReload(ctx context.Context) error {
	_, err := s.systemctl(ctx, "daemon-reload")
	return err
}

func (s *Systemctl) State(ctx context.Context) (string, int, error) {
	out, err := s.systemctl(ctx, "show", s.Unit, "-p", "ActiveState,NRestarts")
	if err != nil {
		return "", 0, err
	}
	var active, restarts string
	for _, l := range strings.Split(string(out), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch k {
		case "ActiveState":
			active = v
		case "NRestarts":
			restarts = v
		}
	}
	n, err := strconv.Atoi(restarts)
	if active == "" || err != nil {
		return "", 0, fmt.Errorf("systemctl show %s: unexpected output %q", s.Unit, out)
	}
	return active, n, nil
}
