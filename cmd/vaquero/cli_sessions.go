package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
	"github.com/stazelabs/vaquero/internal/version"
)

func init() {
	cliCommands["sessions"] = cmdSessions
	cliCommands["session"] = cmdSession
}

// cmdSessions lists the live agent sessions (run Y); --all adds those that
// ended in the last day.
func cmdSessions(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero sessions [--all]")
	all := c.fs.Bool("all", false, "also the sessions that ended in the last day")
	_, err := c.parse(args, 0, 0)
	return c.connected(ctx, err, func() error {
		path := "/api/v1/sessions"
		if *all {
			path += "?all=1"
		}
		var ss []api.Session
		if err := c.call(ctx, "GET", path, nil, &ss); err != nil {
			return err
		}
		c.emit(ss, func() {
			if len(ss) == 0 {
				fmt.Fprintln(c.stdout, "No live sessions.")
				return
			}
			home, _ := os.UserHomeDir()
			now := time.Now()
			rows := [][]string{{"NAME", "AGENT", "BRANCH", "WORKTREE", "PROJECT", "WAITING", "DOING", "SEEN"}}
			for _, s := range ss {
				name := s.Name
				if s.Current {
					name += "*"
				}
				if len(s.SharedWith) > 0 {
					name += " SHARED"
				}
				project := "-"
				if s.Project != nil {
					project = *s.Project
				}
				waiting := s.Waiting
				if s.EndedAt != nil {
					waiting = "ended"
				}
				seen := s.SeenAt
				if t, err := timefmt.Parse(s.SeenAt); err == nil {
					seen = timefmt.Ago(t, now, nil)
				}
				rows = append(rows, []string{name, s.Actor, dash(s.Branch), dash(shortHome(s.Worktree, home)), project, dash(waiting), dash(units.Clip(s.Doing, 60)), seen})
			}
			c.table(rows)
		})
		return nil
	})
}

// dash is s, or "-" for nothing.
func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// shortHome writes a path under home with ~.
func shortHome(p, home string) string {
	if home == "" || p == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return p
}

// cmdSession is vaquero session doing TEXT (the session this shell runs
// in says what it is doing) and vaquero session hook (a coding agent's
// hook, reading its input on standard input).
func cmdSession(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero session doing TEXT | hook"
	verb, rest := splitVerb(args)
	if verb == "hook" {
		return sessionHook(ctx, stdout, stderr, rest)
	}
	c := newCmd(stdout, stderr, usage)
	pos, err := c.parse(args, 2, 2)
	if err == nil && pos[0] != "doing" {
		err = usageError{usage: usage}
	}
	return c.connected(ctx, err, func() error {
		doing, err := text(pos[1])
		if err != nil {
			return err
		}
		var s api.Session
		err = c.call(ctx, "POST", "/api/v1/sessions/current/touch", map[string]string{"doing": doing}, &s)
		if ae, ok := errors.AsType[*client.Error](err); ok && ae.Code == "no_session" {
			return message("No live session found for this shell.")
		}
		if err != nil {
			return err
		}
		c.emit(s, func() {
			if s.Doing == "" {
				fmt.Fprintf(c.stdout, "%s is doing nothing in particular.\n", s.Name)
				return
			}
			fmt.Fprintf(c.stdout, "%s is doing: %s\n", s.Name, s.Doing)
		})
		return nil
	})
}

// hookBudget is all the time vaquero session hook takes, whatever happens:
// a hook must never slow its session.
var hookBudget = 2 * time.Second

// hookInputMax is the most of a hook's input it reads.
const hookInputMax = 1 << 20

// sessionHook is vaquero session hook: it reads a coding agent's hook
// input (JSON) on standard input, adds where the hook's cwd sits in git
// (vq_worktree, vq_repo_root, vq_branch), and posts it to
// /api/v1/sessions/hook with this process's ancestors, so the server finds
// the session the hook runs in. For SessionStart it prints the server's
// context (another live session shares the work) as plain text, which the
// harness adds to the agent's context. It never starts a server, finishes
// within hookBudget, prints nothing else on standard output, and always
// exits 0; with VAQUERO_DEBUG set it says on standard error why it did
// nothing.
func sessionHook(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	debug := os.Getenv("VAQUERO_DEBUG") != ""
	// over is set, under mu, when the command returns: the work left
	// running after a give-up writes nothing more, so nothing lands on
	// stderr after the hook has ended.
	var mu sync.Mutex
	over := false
	logf := func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		if debug && !over {
			fmt.Fprintf(stderr, "vaquero session hook: "+format+"\n", a...)
		}
	}
	defer func() {
		mu.Lock()
		over = true
		mu.Unlock()
	}()
	c := newCmd(io.Discard, io.Discard, "vaquero session hook")
	if _, err := c.parse(args, 0, 0); err != nil {
		logf("%v", err)
		return exitOK
	}
	ctx, cancel := context.WithTimeout(ctx, hookBudget)
	defer cancel()
	done := make(chan string, 1)
	go func() { done <- runHook(ctx, c, logf) }()
	select {
	case out := <-done:
		if out != "" {
			fmt.Fprintln(stdout, out)
		}
	case <-ctx.Done():
		logf("gave up after %v", hookBudget)
	}
	return exitOK
}

// runHook does sessionHook's work and returns what to print ("" for
// nothing).
func runHook(ctx context.Context, c *cmd, logf func(string, ...any)) string {
	in := stdin
	if in == nil {
		in = os.Stdin
	}
	raw, err := io.ReadAll(io.LimitReader(in, hookInputMax+1))
	if err != nil || len(raw) > hookInputMax {
		logf("the input is unreadable or over 1 MiB")
		return ""
	}
	var hook map[string]any
	if err := json.Unmarshal(raw, &hook); err != nil || hook == nil {
		logf("the input isn't a JSON object")
		return ""
	}
	event, _ := hook["hook_event_name"].(string)
	if cwd, _ := hook["cwd"].(string); filepath.IsAbs(cwd) {
		if p, err := gitread.New().PlaceOf(ctx, cwd); err == nil {
			hook["vq_worktree"], hook["vq_repo_root"], hook["vq_branch"] = p.TopLevel, p.RepoRoot, p.Branch
		} else {
			logf("cwd isn't in a git work tree: %v", err)
		}
	}
	// Never start a server: resolve where one would be and ask it.
	p, local, err := client.Resolve(c.server, os.Getenv)
	if err != nil {
		logf("%v", err)
		return ""
	}
	if local {
		p.Token = client.LocalToken(p.DataDir)
	}
	agent := c.agent
	if agent == "" {
		agent = os.Getenv("VAQUERO_AGENT")
	}
	deadline, _ := ctx.Deadline()
	cl := &client.Client{BaseURL: p.URL, Token: p.Token, Agent: agent, Version: version.Version,
		HTTP: &http.Client{Timeout: time.Until(deadline)}}
	body, _ := json.Marshal(hook) // a decoded object always encodes
	var ans api.HookAnswer
	if err := cl.Do(ctx, "POST", "/api/v1/sessions/hook", json.RawMessage(bytes.TrimSpace(body)), &ans); err != nil {
		logf("%v", err)
		return ""
	}
	logf("%s: matched %v", units.Clip(event, 40), ans.Matched)
	if event != "SessionStart" {
		return ""
	}
	return ans.Context
}
