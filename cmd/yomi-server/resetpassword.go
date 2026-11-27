package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/users"
)

// runResetPassword implements "yomi-server reset-password <username>": it
// gives the user (any user, not only a server administrator) a new
// temporary password, which must be changed at the next sign-in, ends the
// user's sessions and prints the password to stdout.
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
	store := users.New(database, nil)

	host := cfg.AdvertiseIP
	if host == "" {
		host = "<server-ip>"
	}
	n, err := store.CountAdmins(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "Cannot read the users:", err)
		return 1
	}
	if n == 0 {
		fmt.Fprintf(stderr, "No administrator exists yet. Open http://%s:%d/admin/ to set up the server.\n", host, cfg.Port)
		return 1
	}

	u, password, err := store.ResetPasswordByName(ctx, args[0])
	switch {
	case errors.Is(err, users.ErrNotFound):
		fmt.Fprintf(stderr, "No user %s.\n", strconv.Quote(args[0]))
		return 1
	case err != nil:
		fmt.Fprintln(stderr, "Resetting the password failed:", err)
		return 1
	}
	fmt.Fprintf(stdout, "New temporary password for %s: %s\n", u.Username, password)
	fmt.Fprintf(stdout, "Sign in at http://%s:%d/web/login and choose your own password.\n", host, cfg.Port)
	fmt.Fprintln(stdout, "If sign-in is still blocked after too many attempts, wait 15 minutes or restart the container.")
	return 0
}
