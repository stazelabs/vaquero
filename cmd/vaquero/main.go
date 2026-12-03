// Command vaquero is the Vaquero ticket tracker: its server and its CLI.
//
// run dispatches the subcommands. serve (serve.go) runs the server: it
// binds the address first and, in local mode, checks the bound socket is
// loopback (hosted mode instead refuses to boot without a password), creates
// a missing data directory 0700 (warning when an existing one is open to
// others), snapshots the database before pending migrations (refusing to
// migrate when the snapshot fails), migrates, mints instance_id once,
// holds the blob backend lock (checkBlobBackend: a VQ_BLOB_STORE or blob
// location other than the recorded one is refused while attachments
// exist), cleans an interrupted import's objects (cleanPending), starts the
// sweep, serves, and on cancel stops the sweep, drains for 30 s and
// checkpoints the WAL. It also holds the data-directory lock and keeps a
// live owner token in {data dir}/token (ensureLocalToken).
//
// Every other command is a client of /api/v1 (cli.go, cli_cmds.go, and one
// cli_*.go per noun). It starts the local server when nothing answers
// and restarts one that runs an older release than itself (after brew
// upgrade; a dev build on either side is left alone). Under brew services,
// on the default data directory only, it never starts a server of its own
// while the service is loaded: it waits for the service manager
// (startLocal, brew.go). A start, a wait for brew services or a restart
// prints "Vaquero is running at URL." once on stderr (tellRunning); the
// upgrade message shows once a run (tellUpgrade).
//
// Shared conventions:
//   - every command takes --server, --agent (or VAQUERO_AGENT) and --json;
//     --json is valid JSON with DEL and U+0080–U+009F as \u escapes
//     (escapeControls);
//   - flags may follow positional arguments, and everything after -- is
//     positional; splitVerb finds a noun's sub-verb after leading flags,
//     reading valued flags from the command's own flag registration;
//   - an unknown flag is a usage error naming it (flagHint), a flag a verb
//     doesn't take is a usage error (cmd.only), and -h or --help print the
//     usage alone;
//   - exit 0 ok, 1 failure, 2 usage, 3 conflict (a stale save prints the
//     current object, printCurrent); wait adds 4 (--timeout passed) and 5
//     (a named decision withdrawn);
//   - cli_renamed.go's table makes every spelling from before run Q exit 2
//     naming the new one, for a release;
//   - text from a repo or another person reaches a terminal without control
//     characters (terminalSafe); piped output is exact.
//
// Commands that need no server: import (cli_import.go), attachment move
// (attachments_move.go) and backup restore and compact (local_cmds.go,
// compact.go) take the data-directory lock with the server stopped
// (lockStopped) and snapshot the database first; backup list, stop, logs
// (logs.go), docs and workflow read only local files. stop and the
// commands that start a server defer to brew services when it runs
// Vaquero on the default data directory (brew.go); every service probe
// goes through serviceProbe, which TestMain replaces so no test asks the
// real service manager.
//
// mcp (mcp.go) is the stdio MCP bridge to POST /mcp and is the agent
// session; session hook (cli_sessions.go) is Claude Code's hook, which
// never starts a server, finishes within hookBudget and always exits 0;
// connect (cli_connect.go) writes the main checkout's .mcp.json and
// .claude/settings.json hooks. import linear (cli_linear.go) is online,
// through the API, unlike import; with --team (cli_linear_api.go) it also
// reads Linear's API, the one command that does, and only with a key.
//
// TestUsageListsEveryCommand walks cliCommands; cli_workflow_test's
// TestWorkflowTextsNameOnlyWhatExists and TestAuditPacksNameOnlyWhatExists
// hold that the prompts and packs name only commands that exist.
//
// In hosted mode serve builds the sign-in Manager and Limiter; with no
// password set it starts waiting (answering only /healthz and the password
// route, 503 to the rest) until one is set, without a restart (VAQ-296). password (cli_password.go,
// noecho_*.go) sets the owner's password: in-process under the
// data-directory lock when the server is stopped (through core, with its
// event), else PUT /api/v1/me/password with the local token. It never starts
// a server and never takes the password as an argument; it uses this
// machine's server unless --server is given on its own command line, refuses
// a running server older than itself, says when a restore or import holds
// the lock, and restores echo on SIGINT, SIGTERM, SIGHUP and SIGQUIT.
//
// With the brew service file present but not loaded (during brew upgrade, or
// after brew services stop --keep) the CLI runs brew services start vaquero
// and never starts a detached server on the default data directory
// (VAQ-316); on Linux with no systemd user manager to reach (brewNoManager:
// an SSH login without lingering, a container) it starts one detached.
//
// connect also writes a missing .vaquero/workflow.md template, never over an
// existing one. audit record KEY KIND and audits KEY (cli_audits.go) are the
// audit record (VAQ-105). workflow settings --check [FILE] reads a settings
// file as the prompts must (VAQ-279). decisions --run lists the decisions
// naming one run (VAQ-290). envfile_test's TestRedactNeverLeaks holds that
// no command prints a secret setting.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/stazelabs/vaquero/internal/config"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/logfile"
	"github.com/stazelabs/vaquero/internal/version"
)

const usage = `usage: vaquero <command>

server:
  serve        run the server (the commands below start it when needed)
  version      print the release, commit and build date
  stop         stop the background server
  password     set the owner's password, for hosted mode (prompts; or reads one line of standard input)
  logs         print the server's log (-n 100, -f to follow, --path)
  backup       list the database snapshots, restore one, or compact the database
  export       write everything to a .tar.gz (vaquero export FILE)
  import       restore an export into an empty instance (vaquero import FILE),
               or Linear's issue CSV into projects (vaquero import linear FILE.csv),
               or a Linear team through its API (vaquero import linear --team KEY)

projects:
  projects     list projects
  project      new, show, edit, re-key, set the icon of or link a project
  brief        show or save a project's brief
  trail        list what a project decided, called and assumed
  stopped      show where a project's work stopped
  statuses     list a project's statuses
  status       new, edit, move or delete a status
  milestones   list a project's milestones
  milestone    new, edit, close or reopen a milestone
  tags         list a project's tags
  tag          edit or delete a tag
  fetch        fetch a project's repository now
  runs         list a project's runs
  run          new, show, edit or delete a run
  audits       list a project's audits and when each last ran
  audit        record that an audit ran (vaquero audit record KEY KIND)

tickets:
  tickets      list a project's tickets
  ticket       show, new, edit, move, transfer, link or unlink a ticket
  comment      new: add a comment to a ticket
  plan         show or save a ticket's plan
  ref          new or delete a ticket's references
  criteria     list a ticket's acceptance criteria, their evidence checked
  criterion    met, reopen or waive an acceptance criterion
  file         print a file from a project's repository
  commits      list the commits on main that name a ticket
  attachment   new, list, delete or move attachments
  worklog      new, next or list a ticket's work log entries
  search       search tickets and comments
  activity     recent changes

agents:
  ready        list the tickets ready to be worked on
  claim        claim a ticket, with a lease (--lease 30m)
  heartbeat    extend your claim's lease
  unclaim      give up your claim
  decisions    list questions, rulings and approvals
  decision     show, ask, rule on, answer or withdraw a decision
  wait         wait until decisions are answered or a ticket is ready
  mcp          an MCP server on standard input and output, for agent clients
  connect      wire this repository's agent sessions to Vaquero (.mcp.json and hooks)
  sessions     list the live agent sessions (--all adds those ended today)
  session      doing TEXT: say what this session is doing; hook: for agent hooks
  workflow     print a workflow prompt or an audit pack template (no server)

setup:
  me           show or edit your profile: name and avatar
  token        new, list or delete API tokens
  server       new, list, use or delete servers to talk to

help:
  open         open the web pages in your browser (vaquero open [KEY|TICKET])
  docs         list the help articles, or print one (vaquero docs cli)

Commands that talk to a server take --server NAME, --agent NAME and --json.
Every command is in: vaquero docs cli
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run is main, testable: it returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if tellRenamed(stderr, args) {
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, version.Line())
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	case "serve":
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintln(stderr, "config:", err)
			return 1
		}
		ctx, stop := shutdownContext()
		defer stop()
		out := stderr
		if w := backgroundLog(stderr); w != nil {
			defer w.Close()
			out = w
		}
		if err := serve(ctx, cfg, newLogger(cfg, out)); err != nil {
			fmt.Fprintln(stderr, "serve:", err)
			return 1
		}
	default:
		if fn, ok := cliCommands[args[0]]; ok {
			return fn(context.Background(), stdout, stderr, args[1:])
		}
		fmt.Fprint(stderr, usage)
		return 2
	}
	return 0
}

// notifyContext is signal.NotifyContext; tests replace it.
var notifyContext = signal.NotifyContext

// shutdownContext is done on the first interrupt or SIGTERM. It then
// releases the signal handler, so a second Ctrl-C during the drain takes the
// default action and ends the process at once. SQLite recovers the WAL on
// the next open, so nothing is lost.
func shutdownContext() (context.Context, context.CancelFunc) {
	ctx, stop := notifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	return ctx, stop
}

// openDB opens the writer (migrated) and a reader pool on path, whose
// directory exists (serve makes it).
func openDB(ctx context.Context, path, backupDir string, now time.Time, logger *slog.Logger) (w, r *sql.DB, err error) {
	w, err = appdb.Open(path)
	if err != nil {
		return nil, nil, err
	}
	if err := snapshotIfPending(ctx, w, backupDir, now, logger); err != nil {
		_ = w.Close()
		return nil, nil, err
	}
	if err := appdb.Migrate(w); err != nil {
		_ = w.Close()
		return nil, nil, err
	}
	// The database is current: a marker from a failed upgrade is done with,
	// so the next upgrade from this version takes a fresh snapshot.
	if err := os.Remove(filepath.Join(backupDir, premigrateMarker)); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.WarnContext(ctx, "clear the snapshot marker", "err", err)
	}
	r, err = appdb.OpenReader(path, 8)
	if err != nil {
		_ = w.Close()
		return nil, nil, err
	}
	return w, r, nil
}

// snapshotIfPending copies the database into backupDir before migrations
// run on it, so an upgrade can always be undone. A fresh database and an
// up-to-date one need none. When the copy fails, nothing is migrated.
//
// A migration that fails leaves the database as it was, and the next boot
// would snapshot it again; a client retrying would then fill the kept
// snapshots with copies of one state and prune the older ones away. So the
// snapshot taken for a version is remembered (premigrateMarker) and reused
// while the database is still at that version; nothing can change it
// meanwhile, since no server runs on it. A boot that finds the database
// current, and a migration that succeeds, clear the marker (openDB).
func snapshotIfPending(ctx context.Context, w *sql.DB, backupDir string, now time.Time, logger *slog.Logger) error {
	applied, newest, err := appdb.Pending(w)
	if err != nil {
		return err
	}
	if applied == 0 || applied >= newest {
		return nil
	}
	marker := filepath.Join(backupDir, premigrateMarker)
	if name, ok := premigrateSnapshot(marker, applied); ok {
		if _, err := os.Stat(filepath.Join(backupDir, name)); err == nil {
			logger.InfoContext(ctx, "snapshot before migrating already taken", "from", applied, "to", newest, "path", filepath.Join(backupDir, name))
			return nil
		}
	}
	info, err := appdb.SnapshotNext(ctx, w, backupDir, appdb.KindPreMigrate, now)
	if err != nil {
		hint := "check that " + backupDir + " can be written"
		if errors.Is(err, appdb.ErrLowSpace) {
			hint = "free some space in " + backupDir
		}
		return fmt.Errorf("the database needs migrating from version %d to %d, but the snapshot before it failed: %v; %s and start vaquero again", applied, newest, err, hint)
	}
	logger.InfoContext(ctx, "snapshot before migrating", "from", applied, "to", newest, "path", filepath.Join(backupDir, info.Name))
	if err := os.WriteFile(marker, fmt.Appendf(nil, "%d %s\n", applied, info.Name), 0o600); err != nil {
		logger.WarnContext(ctx, "remember the snapshot before migrating", "err", err)
	}
	if _, err := appdb.PruneBackups(backupDir, appdb.BackupKeep); err != nil {
		logger.WarnContext(ctx, "prune backups", "err", err)
	}
	return nil
}

// premigrateMarker, in the backups directory, names the snapshot taken
// before migrating from a version: "5 vaquero-20261120-120000.sqlite".
const premigrateMarker = ".before-migrating"

// premigrateSnapshot reads the marker: the snapshot's name when it was taken
// at version applied.
func premigrateSnapshot(path string, applied int64) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var v int64
	var name string
	if _, err := fmt.Sscanf(string(b), "%d %s", &v, &name); err != nil || v != applied || !appdb.BackupNamePattern.MatchString(name) {
		return "", false
	}
	return name, true
}

// backgroundLog is a rotating writer for the log file out is, when out is
// a regular file: {data dir}/vaquero.log for a server the command line
// started in the background (client.EnsureLocal), or the file brew services
// opened for the service ({brew prefix}/var/log/vaquero.log); else nil. The
// log goes through it, and each rotation points standard output and error
// (when it is the same file) at the new file too, so a crash trace from the
// Go runtime lands in the log, not in its .1.
func backgroundLog(out io.Writer) *logfile.Writer {
	f, ok := out.(*os.File)
	if !ok {
		return nil
	}
	a, err := f.Stat()
	if err != nil || !a.Mode().IsRegular() {
		return nil
	}
	path, err := logfile.PathOf(f)
	if err != nil {
		return nil
	}
	b, err := os.Stat(path)
	if err != nil || !os.SameFile(a, b) {
		return nil
	}
	w, err := logfile.Open(path, logfile.Max)
	if err != nil {
		return nil
	}
	w.Redirect(int(f.Fd())) //nolint:gosec // descriptors fit int
	if st, err := os.Stdout.Stat(); err == nil && os.SameFile(st, b) && os.Stdout.Fd() != f.Fd() {
		w.Redirect(int(os.Stdout.Fd())) //nolint:gosec // descriptors fit int
	}
	return w
}

// newLogger builds the process logger: JSON when cfg.LogFormat is "json",
// else text; the level comes from cfg.LogLevel (Info when unreadable).
func newLogger(cfg config.Config, out io.Writer) *slog.Logger {
	var level slog.Level
	if err := level.UnmarshalText([]byte(strings.ToUpper(cfg.LogLevel))); err != nil {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(out, opts))
	}
	return slog.New(slog.NewTextHandler(out, opts))
}
