package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/admins"
	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/db"
)

// runResetPassword implements "yomi-server reset-password <username>": it
// gives the administrator a new temporary password and prints it to stdout.
// It returns the process exit code. The password is written nowhere else.
func runResetPassword(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "Usage: yomi-server reset-password <username>")
		return 2
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "Invalid configuration:", err)
		return 1
	}
	dbPath := filepath.Join(cfg.ConfigDir, "yomi.db")
	if _, err := os.Stat(dbPath); err != nil {
		fmt.Fprintf(stderr, "No database at %s. Is YOMI_CONFIG_DIR right?\n", dbPath)
		return 1
	}
	// The container console runs as root; the server does not.
	if err := dropToFileOwner(dbPath); err != nil {
		fmt.Fprintln(stderr, "Cannot switch to the owner of the database:", err)
		return 1
	}
	database, err := db.Open(dbPath)
	if err != nil {
		fmt.Fprintln(stderr, "Cannot open the database:", err)
		return 1
	}
	defer database.Close()
	store := admins.New(database, nil)

	list, err := store.List(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "Cannot read the administrators:", err)
		return 1
	}
	if len(list) == 0 {
		host := cfg.AdvertiseIP
		if host == "" {
			host = "<server-ip>"
		}
		fmt.Fprintf(stderr, "No administrator exists yet. Open http://%s:%d/admin to set up the server.\n", host, cfg.HTTPPort)
		return 1
	}

	password, err := store.ResetPasswordByName(ctx, args[0])
	switch {
	case errors.Is(err, admins.ErrNotFound), errors.Is(err, admins.ErrInvalidUsername):
		names := make([]string, len(list))
		for i, a := range list {
			names[i] = a.Username
		}
		fmt.Fprintf(stderr, "No administrator %s. Administrators: %s\n", strconv.Quote(args[0]), strings.Join(names, ", "))
		return 1
	case err != nil:
		fmt.Fprintln(stderr, "Resetting the password failed:", err)
		return 1
	}
	fmt.Fprintf(stdout, "New temporary password for %s: %s\n", strings.ToLower(strings.TrimSpace(args[0])), password)
	fmt.Fprintln(stdout, "Sign in and choose your own password.")
	fmt.Fprintln(stdout, "If sign-in is still blocked after too many attempts, wait 15 minutes or restart the container.")
	return 0
}
