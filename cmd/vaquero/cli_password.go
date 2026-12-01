package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/lockfile"
	"github.com/stazelabs/vaquero/internal/version"
)

func init() {
	cliCommands["password"] = cmdPassword
}

// cmdPassword is `vaquero password` (VAQ-267, run AE): set the owner's
// password, the one hosted mode signs in with. It never starts a server.
// With the server stopped it opens this machine's database itself (like
// backup restore: the data directory's lock, migrations, the owner) and
// sets it in core as the owner; with one running it sends
// PUT /api/v1/me/password with the local token. A saved remote server
// (--server on this command line) is sent the same request with its own token and refuses it:
// only the owner, from the machine Vaquero runs on, sets the password.
// The prompts are "New password: " and "Again: " on stderr with echo off;
// when stdin isn't a terminal, one line of it is the password.
func cmdPassword(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero password")
	if _, err := c.parse(args, 0, 0); err != nil {
		return c.finish(err)
	}
	// This machine's own server, unless --server names another on this
	// command line: VAQUERO_SERVER and the saved current one are ignored
	// (VAQ-303), since the password is set from the machine Vaquero runs on.
	which := c.server
	if which == "" {
		which = "local"
	}
	p, local, err := client.Resolve(which, os.Getenv)
	if err != nil {
		return c.finish(err)
	}
	agent := c.agent
	if agent == "" {
		agent = os.Getenv("VAQUERO_AGENT")
	}
	if local {
		// Before asking twice: a restore or import holds the lock and no
		// server answers (VAQ-311).
		if err := maintenanceRunning(p.DataDir); err != nil {
			return c.finish(err)
		}
	}
	pw, err := askPassword(stderr)
	if err != nil {
		return c.finish(err)
	}
	if local {
		cfg, err := localConfig()
		if err != nil {
			return c.finish(err)
		}
		done, err := setPasswordStopped(ctx, cfg.DataDir, cfg.DBPath, agent, pw)
		if done || err != nil {
			if err == nil {
				c.passwordSet()
			}
			return c.finish(err)
		}
	}
	c.client = &client.Client{BaseURL: p.URL, Token: p.Token, Agent: agent, Version: version.Version}
	if err := c.refuseOlderServer(ctx); err != nil {
		return c.finish(err)
	}
	if err := c.call(ctx, "PUT", "/api/v1/me/password", map[string]string{"password": pw}, nil); err != nil {
		return c.finish(err)
	}
	c.passwordSet()
	return exitOK
}

// refuseOlderServer stops the request when the running server is an older
// release than this vaquero (after brew upgrade, say): it has no password
// route and would answer 404. Other commands restart such a server; this
// one never starts or restarts one, so it says what to do (VAQ-314). A dev
// build on either side, or a server that gives no version, is let through.
func (c *cmd) refuseOlderServer(ctx context.Context) error {
	own := version.Version
	if client.IsDev(own) {
		return nil
	}
	// Any answer carries the version, a refusal of the token included.
	_ = c.client.Do(ctx, "GET", "/api/v1/me", nil, nil)
	running := c.client.ServerVersion()
	if running == "" || client.IsDev(running) || !client.Older(running, own) {
		return nil
	}
	return message("The running server is " + running + ", older than this vaquero. Restart it (brew services restart vaquero, or vaquero stop) and run vaquero password again.")
}

// passwordSet says the password was set.
func (c *cmd) passwordSet() {
	c.emit(map[string]bool{"password_set": true}, func() {
		fmt.Fprintln(c.stdout, "Password set. Other signed-in browsers were signed out.")
	})
}

// setPasswordStopped sets the owner's password in dataDir's database when
// no server holds the data directory. done is false, with no error, when a
// server does: the caller asks it instead.
func setPasswordStopped(ctx context.Context, dataDir, dbPath, agent, pw string) (done bool, err error) {
	if err := prepareDataDir(dataDir, slog.New(slog.DiscardHandler)); err != nil {
		return false, err
	}
	release, _, err := lockfile.AcquireRole(dataDir, lockfile.RoleMaintenance)
	if errors.Is(err, lockfile.ErrLocked) {
		if err := maintenanceRunning(dataDir); err != nil {
			return false, err
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer release()
	if agent != "" {
		return false, message(core.PasswordRule)
	}
	logger := slog.New(slog.DiscardHandler)
	w, r, err := openDB(ctx, dbPath, filepath.Join(dataDir, "backups"), localNow(), logger)
	if err != nil {
		return false, fmt.Errorf("database: %w", err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	c := core.New(w, time.Now)
	c.Logger = logger
	owner, err := c.EnsureOwner(ctx)
	if err != nil {
		return false, fmt.Errorf("owner: %w", err)
	}
	err = c.SetPassword(core.WithOrigin(ctx, core.Origin{Surface: core.SurfaceCLI}), owner.ID, pw)
	if inv, ok := errors.AsType[*core.Invalid](err); ok {
		return false, message(inv.Fields["password"])
	}
	return err == nil, err
}

// maintenanceRunning is the refusal when a backup restore or import holds
// the data directory's lock: no server answers then, and the password can
// wait for it to finish. Any other holder, or none, is nil.
func maintenanceRunning(dataDir string) error {
	if _, role, running, _ := lockfile.HolderRole(dataDir); running && role == lockfile.RoleMaintenance {
		return message("A backup restore or import is running; run vaquero password when it finishes.")
	}
	return nil
}

// askPassword reads the new password: on a terminal prompted twice with
// echo off, otherwise one line of standard input (the test seam stdin
// counts as not a terminal).
func askPassword(stderr io.Writer) (string, error) {
	if stdin == nil && isTerminal(int(os.Stdin.Fd())) {
		fd := int(os.Stdin.Fd())
		fmt.Fprint(stderr, "New password: ")
		first, err := readTerminalLine(fd, os.Stdin)
		fmt.Fprintln(stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(stderr, "Again: ")
		again, err := readTerminalLine(fd, os.Stdin)
		fmt.Fprintln(stderr)
		if err != nil {
			return "", err
		}
		if first != again {
			return "", message("The two passwords don't match.")
		}
		return first, nil
	}
	in := stdin
	if in == nil {
		in = os.Stdin
	}
	return readLine(bufio.NewReader(in))
}

// readLine reads up to the first newline and drops exactly one trailing
// "\n" or "\r\n", nothing else: a password may begin or end with spaces.
// Input that ends without a newline is the line as it is.
func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if s, ok := strings.CutSuffix(line, "\r\n"); ok {
		return s, nil
	}
	return strings.TrimSuffix(line, "\n"), nil
}
