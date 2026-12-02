package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/version"
	"github.com/stazelabs/vaquero/internal/workflow"
)

func init() {
	cliCommands["connect"] = cmdConnect
}

const connectUsage = "vaquero connect [KEY] [--agent NAME] [--yes] [--dry-run]"

// hookCommand is the command every hook connect writes runs. It is
// guarded, so a clone without vaquero on its PATH gets no hook error: the
// shell's "not found" goes to /dev/null and the hook exits 0.
const hookCommand = "vaquero session hook 2>/dev/null || true"

// oldHookCommand is what connect wrote before hookCommand; a handler
// running it is ours too, and is upgraded in place.
const oldHookCommand = "vaquero session hook"

// ourHook reports whether a hook handler's command is Vaquero's.
func ourHook(cmd any) bool { return cmd == hookCommand || cmd == oldHookCommand }

// connectHook is one hook vaquero connect writes (run Y, VAQ-235): its
// event, matcher ("" for none), timeout in seconds and whether it runs in
// the background. SessionStart alone isn't async, so its note reaches the
// agent before the first prompt (Y-R9).
type connectHook struct {
	event, matcher string
	timeout        int
	async          bool
}

var connectHooks = []connectHook{
	{"SessionStart", "", 5, false},
	{"Stop", "", 5, true},
	{"Notification", "permission_prompt|idle_prompt", 5, true},
	{"UserPromptSubmit", "", 5, true},
	{"PostToolUse", "", 5, true},
	{"SessionEnd", "", 2, true},
}

// connectFile is one file connect looked at: where, whether it was there,
// its new bytes and what changed ("" for nothing).
type connectFile struct {
	Path    string `json:"path"`
	Existed bool   `json:"existed"`
	Changed bool   `json:"changed"`
	Change  string `json:"change,omitempty"`
	// Skipped is why a proposed file wasn't written: "declined", or "not
	// asked" without a terminal or with --json and no --yes.
	Skipped string `json:"skipped,omitempty"`
	shown   string
	body    []byte
	// mode is what the file is written at: 0644, or an existing file's
	// stricter mode.
	mode os.FileMode
}

// connectResult is connect's --json answer.
type connectResult struct {
	Root    string        `json:"root"`
	DryRun  bool          `json:"dry_run"`
	Files   []connectFile `json:"files"`
	Project string        `json:"project,omitempty"`
	// SetRepo is the command that points a project at this repository,
	// when none (or not the one named) does.
	SetRepo string `json:"set_repo,omitempty"`
	// Proposal is the workflow settings proposed when the repository has
	// none (VAQ-349): the file and where each part came from.
	Proposal *connectProposal `json:"proposal,omitempty"`
}

// connectProposal is the proposal in connect's --json answer: what was
// found ("" for no gate, the template's example otherwise), where from,
// and the file.
type connectProposal struct {
	Gate          string `json:"gate"`
	GateFrom      string `json:"gate_from"`
	TicketBranch  string `json:"ticket_branch"`
	EpicBranch    string `json:"epic_branch"`
	BranchFrom    string `json:"branch_from"`
	CommitSubject string `json:"commit_subject"`
	SubjectFrom   string `json:"subject_from"`
	Text          string `json:"text"`
}

// cmdConnect is vaquero connect: it wires the repository it runs in to
// Vaquero for a coding agent, writing .mcp.json (the vaquero mcp server),
// .claude/settings.json (the session hooks) and, only when it is missing,
// .vaquero/workflow.md (workflow settings proposed from the repository,
// VAQ-349: written with --yes or a yes on a terminal) into the main checkout
// (a linked worktree reads its own copies, so it is connected once its
// branch has the committed files), and says which project uses the
// repository. The two JSON files are merged into, keeping everything
// Vaquero doesn't own, and every file is checked before any is written; a run that would
// change nothing writes nothing.
func cmdConnect(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, connectUsage)
	dry := c.fs.Bool("dry-run", false, "say what would change and write nothing")
	yes := c.fs.Bool("yes", false, "write the proposed workflow settings without asking")
	pos, err := c.parse(args, 0, 1)
	if err != nil {
		return c.finish(err)
	}
	agent := strings.TrimSpace(c.agent)
	if agent == "" {
		agent = strings.TrimSpace(os.Getenv("VAQUERO_AGENT"))
	}
	if agent == "" {
		agent = "claude"
	}
	if !core.ValidAgentName(agent) || strings.HasPrefix(agent, "-") {
		return c.finish(usageError{usage: connectUsage, hint: core.AgentNameRule})
	}
	key := ""
	if len(pos) == 1 {
		key = strings.ToUpper(strings.TrimSpace(pos[0]))
	}
	return c.finish(c.runConnect(ctx, agent, key, *dry, *yes))
}

func (c *cmd) runConnect(ctx context.Context, agent, key string, dry, yes bool) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	repos := gitread.New()
	place, err := repos.PlaceOf(ctx, cwd)
	switch {
	case errors.Is(err, gitread.ErrNotRepo):
		return message("Run vaquero connect inside a git repository.")
	case errors.Is(err, gitread.ErrNoGit), errors.Is(err, gitread.ErrOldGit), errors.Is(err, gitread.ErrVersionUnreadable):
		if m := repos.Missing(); m != "" {
			return message(m)
		}
		return err
	case err != nil:
		return err
	}
	root := place.RepoRoot
	worktree := place.TopLevel != root
	// Paths print relative to the current directory while it is inside
	// the root, else in full (from a linked worktree the files go to the
	// main checkout, and nobody should look for them in the worktree).
	here := cwd
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		here = real
	}
	shown := func(rel string) string {
		abs := filepath.Join(root, rel)
		if up, err := filepath.Rel(root, here); err != nil || up == ".." || strings.HasPrefix(up, ".."+string(filepath.Separator)) {
			return abs
		}
		if r, err := filepath.Rel(here, abs); err == nil {
			return r
		}
		return abs
	}
	mcp, err := planConnectFile(root, ".mcp.json", shown, func(doc *object, path string) (string, error) {
		return mergeMCPServer(doc, path, agent, dry)
	})
	if err != nil {
		return err
	}
	settings, err := planConnectFile(root, filepath.Join(".claude", "settings.json"), shown, func(doc *object, path string) (string, error) {
		return mergeSessionHooks(doc, path, dry)
	})
	if err != nil {
		return err
	}
	sets, err := planSettingsFile(root, shown)
	if err != nil {
		return err
	}
	var prop settingsProposal
	if sets.Changed {
		prop = proposeSettings(ctx, repos, root)
		sets.body = []byte(workflow.ProposeSettings(prop.Proposal))
	}
	res := connectResult{Root: root, DryRun: dry, Files: []connectFile{mcp, settings, sets}}

	// Which project uses the repository: asked before writing, so an
	// unknown key writes nothing; a server that can't be reached doesn't
	// stop the files, which don't depend on the project.
	note, err := c.connectProject(ctx, root, key, dry, &res)
	if err != nil {
		return err
	}

	// The proposal is shown, then written only when the owner says so:
	// --yes, or a yes on a terminal; a dry run never writes it.
	if sets.Changed {
		res.Proposal = &connectProposal{prop.Gate, prop.GateFrom, prop.TicketBranch, prop.EpicBranch, prop.BranchFrom, prop.Subject, prop.SubjectFrom, string(sets.body)}
		if !c.jsonOut {
			c.showProposal(sets, prop)
		}
		f := &res.Files[2]
		switch {
		case dry, yes:
		case !c.jsonOut && connectAsks():
			if !askYes(c.stdout, "Write it? [y/N] ") {
				f.Changed, f.Skipped = false, "declined"
			}
		default:
			f.Changed, f.Skipped = false, "not asked"
		}
		sets = *f
	}

	wrote := false
	for _, f := range res.Files {
		if !f.Changed || dry {
			continue
		}
		path := filepath.Join(root, f.Path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := writeSyncedMode(path, f.body, f.mode); err != nil {
			return err
		}
		wrote = true
	}
	for i := range res.Files {
		res.Files[i].Path = filepath.Join(root, res.Files[i].Path)
	}
	c.emit(res, func() {
		changed := false
		for _, f := range res.Files {
			if !f.Changed {
				continue
			}
			changed = true
			verb := "Wrote"
			switch {
			case dry && f.Existed:
				verb = "Would update"
			case dry:
				verb = "Would write"
			case f.Existed:
				verb = "Updated"
			}
			fmt.Fprintf(c.stdout, "%s %s: %s.\n", verb, f.shown, f.Change)
		}
		switch {
		case sets.Changed && !dry:
			fmt.Fprintf(c.stdout, "Check %s and commit it; the workflow prompts read it from main.\n", sets.shown)
		case sets.Skipped == "declined":
			fmt.Fprintf(c.stdout, "Didn't write %s.\n", sets.shown)
		case sets.Skipped != "":
			fmt.Fprintf(c.stdout, "Didn't write %s: there was no terminal to ask on. Run vaquero connect --yes to write it.\n", sets.shown)
		}
		if !changed && sets.Skipped == "" {
			fmt.Fprintln(c.stdout, "Already connected.")
		}
		if note != "" {
			fmt.Fprintln(c.stdout, note)
		}
		if wrote {
			fmt.Fprintln(c.stdout, "Commit these files so every clone and worktree is connected.")
		}
		if changed && worktree {
			fmt.Fprintln(c.stdout, "This worktree reads them once its branch has the committed files.")
		}
	})
	return nil
}

// connectProject finds the project whose repo path is root (as a
// session's project is found: the paths cleaned, no symlinks resolved, so
// what it says is what a session there will get) and words it. With key,
// that project is the one asked about.
func (c *cmd) connectProject(ctx context.Context, root, key string, dry bool, res *connectResult) (string, error) {
	setRepo := func(k string) string { return "vaquero project edit " + k + " --repo " + shellWord(root) }
	if dry {
		// A dry run starts nothing: it asks a local server only when one
		// already answers.
		p, local, err := client.Resolve(c.server, os.Getenv)
		if err != nil {
			fmt.Fprintf(c.stderr, "vaquero: couldn't check the project: %v\n", err)
			return "", nil
		}
		if local {
			if client.WaitUp(ctx, p.URL, 0) != nil {
				return "Didn't check the project: Vaquero isn't running.", nil
			}
			p.Token = client.LocalToken(p.DataDir)
		}
		c.client = &client.Client{BaseURL: p.URL, Token: p.Token, Version: version.Version}
	} else if err := c.connect(ctx); err != nil {
		fmt.Fprintf(c.stderr, "vaquero: couldn't check the project: %v\n", err)
		return "", nil
	}
	// Ask as the owner: --agent names the agent the files connect, not
	// who asks, and an unknown agent name would be made by the asking.
	c.client.Agent = ""
	var ps []api.Project
	if err := c.call(ctx, "GET", "/api/v1/projects", nil, &ps); err != nil {
		fmt.Fprintf(c.stderr, "vaquero: couldn't check the project: %v\n", err)
		return "", nil
	}
	uses := func(p api.Project) bool { return p.Repo != nil && filepath.Clean(p.Repo.Path) == root }
	if key != "" {
		i := slices.IndexFunc(ps, func(p api.Project) bool { return p.Key == key })
		if i < 0 {
			return "", message("No project " + key + ".")
		}
		if uses(ps[i]) {
			res.Project = key
			return "Project " + key + " uses this repository.", nil
		}
		res.SetRepo = setRepo(key)
		return key + " doesn't use this repository. Set it with: " + res.SetRepo, nil
	}
	var keys []string
	for _, p := range ps {
		if !p.Archived && uses(p) {
			keys = append(keys, p.Key)
		}
	}
	slices.Sort(keys)
	switch len(keys) {
	case 0:
		res.SetRepo = setRepo("KEY")
		return "No project uses this repository. Set one with: " + res.SetRepo, nil
	case 1:
		res.Project = keys[0]
		return "Project " + keys[0] + " uses this repository.", nil
	}
	return "Several projects use this repository: " + strings.Join(keys, ", ") + ".", nil
}

// shellWord is s as one shell word: as it is when it needs no quoting,
// else in single quotes.
func shellWord(s string) string {
	plain := s != ""
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._/:@+,=-~", r) {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// planConnectFile reads root/rel (missing or blank is an empty object),
// merges into it and, when anything changed, encodes the result. Nothing
// is written here.
func planConnectFile(root, rel string, shown func(string) string, merge func(doc *object, path string) (string, error)) (connectFile, error) {
	f := connectFile{Path: rel, shown: shown(rel), mode: 0o644}
	b, err := os.ReadFile(filepath.Join(root, rel))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return f, err
	default:
		f.Existed = true
		if fi, err := os.Stat(filepath.Join(root, rel)); err == nil {
			f.mode = fi.Mode().Perm() & 0o644
		}
	}
	doc := newObject()
	if len(bytes.TrimSpace(b)) > 0 {
		v, err := decodeOrdered(b)
		if err != nil {
			return f, message(f.shown + " isn't valid JSON; fix it or move it aside.")
		}
		o, ok := v.(*object)
		if !ok {
			return f, message(f.shown + " isn't a JSON object; fix it or move it aside.")
		}
		doc = o
	}
	change, err := merge(doc, f.shown)
	if err != nil {
		return f, err
	}
	if change != "" {
		f.Changed, f.Change, f.body = true, change, encodeOrdered(doc)
	}
	return f, nil
}

// planSettingsFile is the workflow settings file (VAQ-186, AC-R14): to be
// proposed when the repository has none (VAQ-349), and nothing at all when it has
// one, whatever it holds, so a filled-in file is never merged or
// rewritten. A path that is there but can't be read (a directory, say) is
// left alone too, and reported as there.
func planSettingsFile(root string, shown func(string) string) (connectFile, error) {
	rel := filepath.FromSlash(workflow.SettingsPath)
	f := connectFile{Path: rel, shown: shown(rel), mode: 0o644}
	switch _, err := os.Lstat(filepath.Join(root, rel)); {
	case errors.Is(err, os.ErrNotExist):
		// Its folder must be missing or a directory, so the write can't
		// fail after the other files were written.
		dir := filepath.Join(root, filepath.Dir(rel))
		// Lstat, not Stat: a .vaquero committed as a link to a folder
		// elsewhere would take the write out of the repository.
		if fi, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			if err != nil || !fi.IsDir() {
				return f, message(shown(filepath.Dir(rel)) + " isn't a folder; fix it or move it aside.")
			}
		}
		// The body is the proposal, made by the caller.
		f.Changed, f.Change = true, "the proposed workflow settings"
	case err != nil:
		return f, err
	default:
		f.Existed = true
	}
	return f, nil
}

// shapeError is a file whose part at where isn't what connect merges into.
func shapeError(path, where, want string) error {
	return message(path + "'s " + where + " isn't " + want + "; fix it or move it aside.")
}

// mergeMCPServer sets mcpServers.vaquero to vaquero mcp --agent agent,
// keeping every other server and key. An entry that is anything else
// (another command, an env, another transport) is replaced whole, so
// nothing of an old entry still steers the new one. It returns what
// changed, worded for dry or done.
func mergeMCPServer(doc *object, path, agent string, dry bool) (string, error) {
	sv, ok := doc.get("mcpServers")
	if !ok {
		sv = newObject()
		doc.set("mcpServers", sv)
	}
	servers, ok := sv.(*object)
	if !ok {
		return "", shapeError(path, "mcpServers", "a JSON object")
	}
	args := []any{"mcp", "--agent", agent}
	cur, ok := servers.get("vaquero")
	if !ok {
		e := newObject()
		e.set("command", "vaquero")
		e.set("args", args)
		servers.set("vaquero", e)
		return tense(dry, "add", "added") + " the vaquero server", nil
	}
	if connectedEntry(cur, args) {
		return "", nil
	}
	e := newObject()
	e.set("command", "vaquero")
	e.set("args", args)
	servers.set("vaquero", e)
	return tense(dry, "replace", "replaced") + " the vaquero server with vaquero mcp --agent " + agent, nil
}

// connectedEntry reports whether v is exactly our entry: command and args
// as connect writes them, and nothing else but a stdio type.
func connectedEntry(v any, args []any) bool {
	e, ok := v.(*object)
	if !ok {
		return false
	}
	for _, k := range e.keys {
		switch k {
		case "command", "args":
		case "type":
			if e.vals[k] != "stdio" {
				return false
			}
		default:
			return false
		}
	}
	cmd, _ := e.get("command")
	have, _ := e.get("args")
	return cmd == "vaquero" && sameStrings(have, args)
}

func sameStrings(v any, want []any) bool {
	have, ok := v.([]any)
	return ok && slices.Equal(have, want)
}

func tense(dry bool, base, past string) string {
	if dry {
		return base
	}
	return past
}

// mergeSessionHooks puts Vaquero's handler once in each connectHooks
// event, in a matcher group of its own, keeping every other group and
// handler in its order. Ours (a handler whose command is hookCommand, or
// oldHookCommand, which is upgraded)
// already in a group with the right matcher is updated in place; ours
// under another matcher, or a second copy, is taken out (and its group,
// when that leaves it empty).
func mergeSessionHooks(doc *object, path string, dry bool) (string, error) {
	hv, ok := doc.get("hooks")
	if !ok {
		hv = newObject()
		doc.set("hooks", hv)
	}
	hooks, ok := hv.(*object)
	if !ok {
		return "", shapeError(path, "hooks", "a JSON object")
	}
	added, updated := 0, 0
	for _, h := range connectHooks {
		ev, ok := hooks.get(h.event)
		if !ok {
			ev = []any{}
		}
		groups, ok := ev.([]any)
		if !ok {
			return "", shapeError(path, "hooks."+h.event, "a list")
		}
		found, changed := false, false
		out := make([]any, 0, len(groups)+1)
		for _, g := range groups {
			group, ok := g.(*object)
			if !ok {
				out = append(out, g)
				continue
			}
			list, _ := group.get("hooks")
			handlers, ok := list.([]any)
			if !ok {
				out = append(out, g)
				continue
			}
			keep := make([]any, 0, len(handlers))
			removed := false
			for _, x := range handlers {
				handler, ok := x.(*object)
				if !ok {
					keep = append(keep, x)
					continue
				}
				if cmd, _ := handler.get("command"); !ourHook(cmd) {
					keep = append(keep, x)
					continue
				}
				if !found && matcherOf(group) == h.matcher {
					found = true
					if setHookHandler(handler, h) {
						changed = true
					}
					keep = append(keep, x)
					continue
				}
				removed, changed = true, true
			}
			if removed {
				if len(keep) == 0 {
					continue
				}
				group.set("hooks", keep)
			}
			out = append(out, g)
		}
		if !found {
			group := newObject()
			if h.matcher != "" {
				group.set("matcher", h.matcher)
			}
			handler := newObject()
			setHookHandler(handler, h)
			group.set("hooks", []any{handler})
			out = append(out, group)
		}
		switch {
		case !found && !changed:
			added++
		case changed:
			updated++
		}
		if !found || changed {
			hooks.set(h.event, out)
		}
	}
	var parts []string
	if added > 0 {
		parts = append(parts, tense(dry, "add", "added")+" "+hookCount(added))
	}
	if updated > 0 {
		parts = append(parts, tense(dry, "update", "updated")+" "+hookCount(updated))
	}
	return strings.Join(parts, " and "), nil
}

func hookCount(n int) string {
	if n == 1 {
		return "1 hook"
	}
	return fmt.Sprintf("%d hooks", n)
}

// matcherOf is a group's matcher, "" for none ("*" matches everything,
// as none does).
func matcherOf(group *object) string {
	m, _ := group.get("matcher")
	s, _ := m.(string)
	if s == "*" {
		return ""
	}
	return s
}

// setHookHandler makes handler h's: type command, our command, h's
// timeout, async true or absent. It reports whether anything changed.
func setHookHandler(handler *object, h connectHook) bool {
	typ, _ := handler.get("type")
	cmd, _ := handler.get("command")
	timeout, _ := handler.get("timeout")
	async, hasAsync := handler.get("async")
	same := typ == "command" && cmd == hookCommand && sameNumber(timeout, h.timeout) &&
		(h.async && async == true || !h.async && !hasAsync)
	if same {
		return false
	}
	handler.set("type", "command")
	handler.set("command", hookCommand)
	handler.set("timeout", h.timeout)
	if h.async {
		handler.set("async", true)
	} else {
		handler.del("async")
	}
	return true
}

func sameNumber(v any, n int) bool {
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		return err == nil && f == float64(n)
	case int:
		return t == n
	}
	return false
}

// showProposal prints the proposed settings file and where its parts came
// from, before connect asks or writes. What came from the repository is
// branch prefixes held to letters, digits, _ and - and fixed words, and
// it is made terminal-safe all the same.
func (c *cmd) showProposal(f connectFile, p settingsProposal) {
	fmt.Fprintf(c.stdout, "Proposed %s, from this repository:\n\n", f.shown)
	for line := range strings.SplitSeq(strings.TrimRight(terminalSafe(string(f.body)), "\n"), "\n") {
		fmt.Fprintln(c.stdout, strings.TrimRight("    "+line, " "))
	}
	fmt.Fprintln(c.stdout)
	fmt.Fprintln(c.stdout, terminalSafe("Gate: "+p.GateFrom+"."))
	fmt.Fprintln(c.stdout, terminalSafe("Branches: "+p.BranchFrom+"."))
	fmt.Fprintln(c.stdout, terminalSafe("Commit subject: "+p.SubjectFrom+"."))
	fmt.Fprintln(c.stdout, "Merge, hard stops and audits: the template's examples.")
}
