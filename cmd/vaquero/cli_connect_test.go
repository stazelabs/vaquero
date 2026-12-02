package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/workflow"
)

// connectRepo makes a repo with a commit on main and returns it with its
// root as git spells it (symlinks resolved).
func connectRepo(t *testing.T) (*gittest.R, string) {
	t.Helper()
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "x", "one")
	root, err := filepath.EvalSymlinks(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return r, root
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, b)
	}
	return m
}

func putFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fileBytes(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s exists: %v", path, err)
	}
}

const otherSettings = `{
  "permissions": {"allow": ["Bash(make test)"]},
  "hooks": {
    "Stop": [{"hooks": [{"type": "command", "command": "notify-me && echo <done>"}]}],
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "check"}]}],
    "PostToolUse": [{"hooks": [{"type": "command", "command": "vaquero session hook", "timeout": 30}]}]
  },
  "model": "x"
}
`

// Run Y, VAQ-235: connect run in a linked worktree writes both files into
// the main checkout, keeps what was there, and a second run changes
// nothing.
func TestCLIConnectWritesTheMainCheckout(t *testing.T) {
	cliEnv(t)
	r, root := connectRepo(t)
	mustCLI(t, "project", "edit", "VAQ", "--repo", root)
	wt := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", "-b", "feature/y", wt)
	putFile(t, filepath.Join(root, ".mcp.json"), `{"mcpServers": {"other": {"command": "x"}}, "z": 1}`)
	putFile(t, filepath.Join(root, ".claude", "settings.json"), otherSettings)
	t.Chdir(wt)

	out := mustCLI(t, "connect", "--agent", "builder", "--yes")
	mcpPath := filepath.Join(root, ".mcp.json")
	setPath := filepath.Join(root, ".claude", "settings.json")
	for _, want := range []string{
		"Updated " + mcpPath + ": added the vaquero server.",
		"Updated " + setPath + ": added 5 hooks and updated 1 hook.",
		"Wrote " + filepath.Join(root, ".vaquero", "workflow.md") + ": the proposed workflow settings.",
		"Check " + filepath.Join(root, ".vaquero", "workflow.md") + " and commit it; the workflow prompts read it from main.",
		"Project VAQ uses this repository.",
		"Commit these files so every clone and worktree is connected.",
		"This worktree reads them once its branch has the committed files.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	assertNoFile(t, filepath.Join(wt, ".mcp.json"))
	assertNoFile(t, filepath.Join(wt, ".claude", "settings.json"))
	assertNoFile(t, filepath.Join(wt, ".vaquero"))
	setsPath := filepath.Join(root, ".vaquero", "workflow.md")
	proposed := fileBytes(t, setsPath)
	if _, problems := workflow.ParseSettings(proposed); len(problems) != 0 {
		t.Fatalf("the proposal doesn't read: %+v\n%s", problems, proposed)
	}

	// .mcp.json: the other server and key kept, in order, and ours added.
	mcp := fileBytes(t, mcpPath)
	want := `{
  "mcpServers": {
    "other": {
      "command": "x"
    },
    "vaquero": {
      "command": "vaquero",
      "args": [
        "mcp",
        "--agent",
        "builder"
      ]
    }
  },
  "z": 1
}
`
	if mcp != want {
		t.Fatalf(".mcp.json:\n%s", mcp)
	}

	// settings.json: other keys and hooks kept, in order and unescaped;
	// ours once per event with the table's fields.
	set := fileBytes(t, setPath)
	if !strings.Contains(set, `"notify-me && echo <done>"`) {
		t.Fatalf("the other hook was re-escaped:\n%s", set)
	}
	if strings.Index(set, `"permissions"`) > strings.Index(set, `"hooks"`) || strings.Index(set, `"hooks"`) > strings.Index(set, `"model"`) {
		t.Fatalf("key order changed:\n%s", set)
	}
	m := readJSON(t, setPath)
	hooks := m["hooks"].(map[string]any)
	if pre := hooks["PreToolUse"].([]any); len(pre) != 1 {
		t.Fatalf("PreToolUse: %v", pre)
	}
	type spec struct {
		matcher string
		timeout float64
		async   bool
	}
	for event, s := range map[string]spec{
		"SessionStart": {"", 5, false}, "Stop": {"", 5, true},
		"Notification": {"permission_prompt|idle_prompt", 5, true}, "UserPromptSubmit": {"", 5, true},
		"PostToolUse": {"", 5, true}, "SessionEnd": {"", 2, true},
	} {
		groups := hooks[event].([]any)
		ours := 0
		for _, g := range groups {
			g := g.(map[string]any)
			for _, h := range g["hooks"].([]any) {
				h := h.(map[string]any)
				if h["command"] != hookCommand {
					continue
				}
				ours++
				matcher, _ := g["matcher"].(string)
				async, _ := h["async"].(bool)
				if h["type"] != "command" || matcher != s.matcher || h["timeout"] != s.timeout || async != s.async {
					t.Errorf("%s: %v in %v", event, h, g)
				}
				if _, has := h["async"]; !s.async && has {
					t.Errorf("%s carries async", event)
				}
			}
		}
		if ours != 1 {
			t.Errorf("%s: %d of ours", event, ours)
		}
	}
	if stop := hooks["Stop"].([]any); len(stop) != 2 || !strings.Contains(stop[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string), "notify-me") {
		t.Fatalf("Stop: %v", stop)
	}
	for _, p := range []string{mcpPath, setPath, setsPath} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o644 {
			t.Fatalf("%s: %v %v", p, fi.Mode(), err)
		}
		assertNoFile(t, p+".tmp")
	}

	// Again: nothing to do, nothing written.
	before := []string{fileBytes(t, mcpPath), fileBytes(t, setPath)}
	out = mustCLI(t, "connect", "--agent", "builder")
	if !strings.Contains(out, "Already connected.") || strings.Contains(out, "Commit these") || strings.Contains(out, "Updated") || strings.Contains(out, "Proposed") {
		t.Fatalf("second run:\n%s", out)
	}
	if fileBytes(t, setsPath) != proposed {
		t.Fatal("the second run rewrote the settings file")
	}
	if fileBytes(t, mcpPath) != before[0] || fileBytes(t, setPath) != before[1] {
		t.Fatal("the second run rewrote a file")
	}

	// Another agent name changes only the server.
	out = mustCLI(t, "connect", "--agent", "other")
	if !strings.Contains(out, "Updated "+mcpPath+": replaced the vaquero server with vaquero mcp --agent other.") || strings.Contains(out, "settings.json") {
		t.Fatalf("new agent:\n%s", out)
	}
}

// A fresh repo, run at its root: relative paths, files created, .claude
// made, the agent name from VAQUERO_AGENT else claude.
func TestCLIConnectFreshRepo(t *testing.T) {
	cliEnv(t)
	_, root := connectRepo(t)
	t.Chdir(root)
	t.Setenv("VAQUERO_AGENT", "")
	out := mustCLI(t, "connect")
	for _, want := range []string{
		"Wrote .mcp.json: added the vaquero server.",
		"Wrote .claude/settings.json: added 6 hooks.",
		"Proposed .vaquero/workflow.md, from this repository:",
		"Didn't write .vaquero/workflow.md: there was no terminal to ask on. Run vaquero connect --yes to write it.",
		"No project uses this repository. Set one with: vaquero project edit KEY --repo " + root,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	if args := readJSON(t, filepath.Join(root, ".mcp.json"))["mcpServers"].(map[string]any)["vaquero"].(map[string]any)["args"].([]any); args[2] != "claude" {
		t.Fatalf("%v", args)
	}
	if fi, err := os.Stat(filepath.Join(root, ".claude")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf(".claude: %v %v", fi.Mode(), err)
	}

	// VAQUERO_AGENT names it when --agent doesn't.
	t.Setenv("VAQUERO_AGENT", "envy")
	if out := mustCLI(t, "connect"); !strings.Contains(out, "--agent envy") {
		t.Fatalf("%s", out)
	}
}

// --dry-run says what it would do and writes nothing.
func TestCLIConnectDryRun(t *testing.T) {
	cliEnv(t)
	_, root := connectRepo(t)
	t.Chdir(root)
	out := mustCLI(t, "connect", "--dry-run", "--agent", "builder")
	for _, want := range []string{"Would write .mcp.json: add the vaquero server.", "Would write .claude/settings.json: add 6 hooks.",
		"Would write .vaquero/workflow.md: the proposed workflow settings.", "Proposed .vaquero/workflow.md, from this repository:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "Commit these") || strings.Contains(out, "Check .vaquero") || strings.Contains(out, "Write it?") {
		t.Fatalf("%s", out)
	}
	assertNoFile(t, filepath.Join(root, ".mcp.json"))
	assertNoFile(t, filepath.Join(root, ".claude"))
	assertNoFile(t, filepath.Join(root, ".vaquero"))

	putFile(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"vaquero":{"command":"vaquero","args":["mcp","--agent","old"]}}}`)
	out = mustCLI(t, "connect", "--dry-run", "--agent", "builder")
	if !strings.Contains(out, "Would update .mcp.json: replace the vaquero server with vaquero mcp --agent builder.") {
		t.Fatalf("%s", out)
	}
	if !strings.Contains(fileBytes(t, filepath.Join(root, ".mcp.json")), `"old"`) {
		t.Fatal("dry run wrote .mcp.json")
	}
}

// Invalid JSON in either file is refused before either is written.
func TestCLIConnectRefusesInvalidJSON(t *testing.T) {
	cliEnv(t)
	_, root := connectRepo(t)
	t.Chdir(root)
	putFile(t, filepath.Join(root, ".claude", "settings.json"), `{"hooks": `)
	code, _, errOut := cli(t, "connect")
	if code != 1 || strings.TrimSpace(errOut) != ".claude/settings.json isn't valid JSON; fix it or move it aside." {
		t.Fatalf("%d %q", code, errOut)
	}
	assertNoFile(t, filepath.Join(root, ".mcp.json"))

	putFile(t, filepath.Join(root, ".claude", "settings.json"), `{"hooks": {"Stop": {}}}`)
	code, _, errOut = cli(t, "connect")
	if code != 1 || !strings.Contains(errOut, ".claude/settings.json's hooks.Stop isn't a list; fix it or move it aside.") {
		t.Fatalf("%d %q", code, errOut)
	}
	putFile(t, filepath.Join(root, ".claude", "settings.json"), `{}`)
	putFile(t, filepath.Join(root, ".mcp.json"), `[1]`)
	code, _, errOut = cli(t, "connect")
	if code != 1 || strings.TrimSpace(errOut) != ".mcp.json isn't a JSON object; fix it or move it aside." {
		t.Fatalf("%d %q", code, errOut)
	}
	if fileBytes(t, filepath.Join(root, ".claude", "settings.json")) != `{}` {
		t.Fatal("settings.json was written")
	}
}

// A named project with another (or no) repo path gets the line that sets
// it, and the files are written anyway; an unknown key writes nothing;
// several projects on one repo are listed.
func TestCLIConnectProjectMatch(t *testing.T) {
	cliEnv(t)
	_, root := connectRepo(t)
	t.Chdir(root)
	out := mustCLI(t, "connect", "vaq")
	if !strings.Contains(out, "VAQ doesn't use this repository. Set it with: vaquero project edit VAQ --repo "+root) {
		t.Fatalf("%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, ".mcp.json")); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := cli(t, "connect", "NOPE")
	if code != 1 || strings.TrimSpace(errOut) != "No project NOPE." {
		t.Fatalf("%d %q", code, errOut)
	}

	mustCLI(t, "project", "edit", "VAQ", "--repo", root)
	mustCLI(t, "project", "new", "OTH", "Other")
	mustCLI(t, "project", "edit", "OTH", "--repo", root)
	out = mustCLI(t, "connect")
	if !strings.Contains(out, "Several projects use this repository: OTH, VAQ.") {
		t.Fatalf("%s", out)
	}
	if out := mustCLI(t, "connect", "OTH"); !strings.Contains(out, "Project OTH uses this repository.") {
		t.Fatalf("%s", out)
	}
}

// Outside a work tree connect exits 1; a bad agent name is refused.
func TestCLIConnectRefusals(t *testing.T) {
	cliEnv(t)
	t.Chdir(t.TempDir())
	code, _, errOut := cli(t, "connect")
	if code != 1 || strings.TrimSpace(errOut) != "Run vaquero connect inside a git repository." {
		t.Fatalf("%d %q", code, errOut)
	}
	_, root := connectRepo(t)
	t.Chdir(root)
	for _, bad := range []string{"-x", "a/b"} {
		if code, _, errOut := cli(t, "connect", "--agent="+bad); code != 2 || !strings.Contains(errOut, "Agent names are") {
			t.Fatalf("%q: %d %q", bad, code, errOut)
		}
	}
	if code, _, _ := cli(t, "connect", "A", "B"); code != 2 {
		t.Fatalf("two keys: %d", code)
	}
	assertNoFile(t, filepath.Join(root, ".mcp.json"))
}

// With no server to ask, connect still writes the files, and every hook
// it wrote exits 0 printing nothing.
func TestCLIConnectWithoutAServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	cfg := client.Config{Profiles: []client.Profile{{Name: "gone", URL: "http://127.0.0.1:1", Token: "vq_x"}}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VAQUERO_SERVER", "gone")
	_, root := connectRepo(t)
	t.Chdir(root)
	code, out, errOut := cli(t, "connect")
	if code != 0 || !strings.Contains(out, "Wrote .mcp.json") || !strings.Contains(errOut, "couldn't check the project") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	hooks := readJSON(t, filepath.Join(root, ".claude", "settings.json"))["hooks"].(map[string]any)
	for event, groups := range hooks {
		for _, g := range groups.([]any) {
			for _, h := range g.(map[string]any)["hooks"].([]any) {
				if c := h.(map[string]any)["command"]; c != hookCommand {
					t.Fatalf("%v", c)
				}
				in := `{"hook_event_name": "` + event + `", "session_id": "s", "cwd": "` + root + `"}`
				code, out, _ := hookCLI(t, in)
				if code != 0 || out != "" {
					t.Fatalf("%s: %d %q", event, code, out)
				}
			}
		}
	}
}

// From a subdirectory paths print relative to it; an entry with more than
// ours is replaced whole; a stricter mode is kept; --json answers.
func TestCLIConnectFromASubdirectory(t *testing.T) {
	cliEnv(t)
	_, root := connectRepo(t)
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(root, ".mcp.json")
	putFile(t, mcpPath, `{"mcpServers":{"vaquero":{"command":"vaquero","args":["mcp","--agent","builder"],"env":{"VAQUERO_SERVER":"work"}}}}`)
	if err := os.Chmod(mcpPath, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	out := mustCLI(t, "connect", "--agent", "builder")
	for _, want := range []string{
		"Updated ../.mcp.json: replaced the vaquero server with vaquero mcp --agent builder.",
		"Wrote ../.claude/settings.json: added 6 hooks.",
		"Didn't write ../.vaquero/workflow.md: there was no terminal to ask on.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "This worktree") {
		t.Fatalf("not a linked worktree:\n%s", out)
	}
	if b := fileBytes(t, mcpPath); strings.Contains(b, "env") {
		t.Fatalf("the old entry's env was kept:\n%s", b)
	}
	if fi, err := os.Stat(mcpPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi.Mode(), err)
	}
	if fi, err := os.Stat(filepath.Join(root, ".claude", "settings.json")); err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("settings mode: %v %v", fi.Mode(), err)
	}
	var res struct {
		Root  string
		Files []struct {
			Path    string
			Changed bool
		}
	}
	if err := json.Unmarshal([]byte(mustCLI(t, "connect", "--agent", "builder", "--json")), &res); err != nil {
		t.Fatal(err)
	}
	if res.Root != root || len(res.Files) != 3 || res.Files[0].Path != mcpPath || res.Files[0].Changed || res.Files[1].Changed ||
		res.Files[2].Path != filepath.Join(root, ".vaquero", "workflow.md") || res.Files[2].Changed {
		t.Fatalf("%+v", res)
	}
}

// VAQ-186, AC-R14: the settings are proposed only when the file is
// missing; one holding anything is never touched, and --json lists it.
func TestCLIConnectSettingsFile(t *testing.T) {
	cliEnv(t)
	_, root := connectRepo(t)
	t.Chdir(root)
	sets := filepath.Join(root, ".vaquero", "workflow.md")
	var res struct {
		Files []struct {
			Path    string
			Existed bool
			Changed bool
			Change  string
		}
	}
	if err := json.Unmarshal([]byte(mustCLI(t, "connect", "--dry-run", "--json")), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 3 || res.Files[2].Path != sets || res.Files[2].Existed || !res.Files[2].Changed || res.Files[2].Change != "the proposed workflow settings" {
		t.Fatalf("%+v", res)
	}
	assertNoFile(t, filepath.Join(root, ".vaquero"))

	// A .vaquero that isn't a folder is refused before anything is
	// written.
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(root, ".vaquero")); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := cli(t, "connect"); code != 1 || strings.TrimSpace(errOut) != ".vaquero isn't a folder; fix it or move it aside." {
		t.Fatalf("%d %q", code, errOut)
	}
	assertNoFile(t, filepath.Join(root, ".mcp.json"))
	if err := os.Remove(filepath.Join(root, ".vaquero")); err != nil {
		t.Fatal(err)
	}
	// Nor is a .vaquero that links to a real folder outside: the write
	// would leave the repository (review of run AI).
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".vaquero")); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := cli(t, "connect", "--yes"); code != 1 || strings.TrimSpace(errOut) != ".vaquero isn't a folder; fix it or move it aside." {
		t.Fatalf("%d %q", code, errOut)
	}
	assertNoFile(t, filepath.Join(outside, "workflow.md"))
	if err := os.Remove(filepath.Join(root, ".vaquero")); err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{"", "## Gate\n\nmine\n"} {
		putFile(t, sets, body)
		if err := os.Chmod(sets, 0o600); err != nil {
			t.Fatal(err)
		}
		out := mustCLI(t, "connect")
		if strings.Contains(out, "workflow.md") || strings.Contains(out, "Proposed") {
			t.Fatalf("%q: %s", body, out)
		}
		if fileBytes(t, sets) != body {
			t.Fatalf("%q was rewritten", body)
		}
		if fi, err := os.Stat(sets); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v %v", fi.Mode(), err)
		}
		if err := json.Unmarshal([]byte(mustCLI(t, "connect", "--json")), &res); err != nil || res.Files[2].Changed || !res.Files[2].Existed {
			t.Fatalf("%v %+v", err, res)
		}
	}
}

// A root with a space prints a project edit line the shell reads as one
// path.
func TestCLIConnectQuotesTheRoot(t *testing.T) {
	cliEnv(t)
	r, _ := connectRepo(t)
	dir := filepath.Join(t.TempDir(), "my repo")
	if err := os.Rename(r.Dir, dir); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	out := mustCLI(t, "connect")
	if !strings.Contains(out, "Set one with: vaquero project edit KEY --repo '"+root+"'") {
		t.Fatalf("%s", out)
	}
	if got := shellWord("/a/it's"); got != `'/a/it'\''s'` {
		t.Fatalf("%s", got)
	}
}

// A dry run never starts the local server: with none answering it skips
// the project check.
func TestCLIConnectDryRunStartsNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("VAQUERO_SERVER", "")
	t.Setenv("VAQUERO_PROFILE", "")
	data := t.TempDir()
	t.Setenv("VQ_DATA_DIR", data)
	t.Setenv("VQ_ADDR", "127.0.0.1:1")
	_, root := connectRepo(t)
	t.Chdir(root)
	out := mustCLI(t, "connect", "--dry-run")
	if !strings.Contains(out, "Didn't check the project: Vaquero isn't running.") {
		t.Fatalf("%s", out)
	}
	if ents, err := os.ReadDir(data); err != nil || len(ents) != 0 {
		t.Fatalf("the data directory was touched: %v %v", ents, err)
	}
	assertNoFile(t, filepath.Join(root, ".mcp.json"))
}

// The ordered reader and writer keep keys, numbers and strings as
// written, and refuse trailing data and deep nesting.
func TestOrderedJSON(t *testing.T) {
	in := `{"b": 1.50, "a": [true, null, "<&>"], "e": {}, "f": [], "b": 2e3}`
	v, err := decodeOrdered([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"b\": 2e3,\n  \"a\": [\n    true,\n    null,\n    \"<&>\"\n  ],\n  \"e\": {},\n  \"f\": []\n}\n"
	if got := string(encodeOrdered(v)); got != want {
		t.Fatalf("%s", got)
	}
	for _, bad := range []string{`{} {}`, `{"a": }`, strings.Repeat("[", 300) + strings.Repeat("]", 300)} {
		if _, err := decodeOrdered([]byte(bad)); err == nil {
			t.Errorf("%q decoded", bad)
		}
	}
}

// Run Y final review: the hook command works in a clone without vaquero
// on its PATH: no output, no error, exit 0.
func TestHookCommandWithoutVaquero(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", hookCommand)
	cmd.Env = []string{"PATH=" + t.TempDir()}
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart"}`)
	out, err := cmd.CombinedOutput()
	if err != nil || len(out) != 0 {
		t.Fatalf("%v %q", err, out)
	}
}

// Ours under another matcher, or twice, ends up once in a group of its
// own; others' handlers sharing a group stay.
func TestMergeSessionHooksMovesStrays(t *testing.T) {
	in := `{"hooks": {"Notification": [
	  {"matcher": "other", "hooks": [{"type": "command", "command": "keep"}, {"type": "command", "command": "vaquero session hook"}]},
	  {"hooks": [{"type": "command", "command": "vaquero session hook"}]}
	], "Stop": [{"matcher": "*", "hooks": [{"type": "command", "command": "vaquero session hook", "timeout": 5.0, "async": true}]}]}}`
	v, err := decodeOrdered([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	change, err := mergeSessionHooks(v.(*object), "s", false)
	// Stop's handler was right but for the old, unguarded command.
	if err != nil || change != "added 4 hooks and updated 2 hooks" {
		t.Fatalf("%q %v", change, err)
	}
	var m struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Command string }
		}
	}
	if err := json.Unmarshal(encodeOrdered(v), &m); err != nil {
		t.Fatal(err)
	}
	n := m.Hooks["Notification"]
	if len(n) != 2 || n[0].Matcher != "other" || len(n[0].Hooks) != 1 || n[0].Hooks[0].Command != "keep" ||
		n[1].Matcher != "permission_prompt|idle_prompt" || n[1].Hooks[0].Command != hookCommand {
		t.Fatalf("%+v", n)
	}
	if again, _ := mergeSessionHooks(v.(*object), "s", false); again != "" {
		t.Fatalf("again: %q", again)
	}
}
