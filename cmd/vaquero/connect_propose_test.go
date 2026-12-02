package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/workflow"
)

// VAQ-349: a Makefile's rules are read, not its assignments, recipes,
// comments or special targets.
func TestMakeTargets(t *testing.T) {
	src := "X := test\nY ::= lint\nZ ?= a:b\n.PHONY: vet\n# check: no\n\techo test: no\n$(T): x\ntest lint: deps\nall:: build\ncheck:\n"
	got := makeTargets(src)
	var names []string
	for n := range got {
		names = append(names, n)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"all", "check", "lint", "test"}) {
		t.Fatalf("%v", names)
	}
}

func TestNpmGate(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`{"scripts": {"test": "vitest", "lint": "eslint .", "build": "x"}}`, "npm run lint && npm test"},
		{`{"scripts": {"test": "echo \"Error: no test specified\" && exit 1"}}`, ""},
		{`{"scripts": {"check": "svelte-check", "test": ""}}`, "npm run check"},
		{`{"scripts": {"test": 1}}`, ""},
		{`{"name": "x"}`, ""},
		{`not json`, ""},
	} {
		if got, _ := npmGate([]byte(tc.in)); got != tc.want {
			t.Errorf("%s: %q", tc.in, got)
		}
	}
}

func TestProposeBranchPatterns(t *testing.T) {
	for _, tc := range []struct {
		name         string
		in           []string
		ticket, epic string
	}{
		{"too few", []string{"feature/a", "feature/b"}, workflow.DefaultTicketBranch, workflow.DefaultEpicBranch},
		{"folders", []string{"feature/a", "feature/b", "fix/c", "feature/d"}, "feature/{key}-{number}-{slug}", "feature/{run}"},
		{"runs", []string{"run-ai", "run-ah", "vaq-12-x", "run-ag"}, workflow.DefaultTicketBranch, "run-{run}"},
		{"epic folders", []string{"epic/a", "epic/b", "c"}, workflow.DefaultTicketBranch, "epic/{run}"},
		{"ticket keys", []string{"vaq-1-a", "vaq-2-b", "abc-3"}, workflow.DefaultTicketBranch, workflow.DefaultEpicBranch},
		{"no majority", []string{"feature/a", "fix/b", "chore/c", "docs/d"}, workflow.DefaultTicketBranch, workflow.DefaultEpicBranch},
		{"half is no majority", []string{"feature/a", "feature/b", "x", "y"}, workflow.DefaultTicketBranch, workflow.DefaultEpicBranch},
		{"odd folder", []string{"a.b/x", "a.b/y", "a.b/z"}, workflow.DefaultTicketBranch, workflow.DefaultEpicBranch},
	} {
		ticket, epic, from := proposeBranchPatterns(tc.in)
		if ticket != tc.ticket || epic != tc.epic || from == "" {
			t.Errorf("%s: %q %q %q", tc.name, ticket, epic, from)
		}
	}
}

func TestProposeSubject(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want string
	}{
		{"too few", []string{"a", "b"}, workflow.DefaultSubject},
		{"areas", []string{"Board: x (VAQ-1)", "fix: y", "Core: z", "Update readme"}, workflow.DefaultSubject},
		{"plain", []string{"Add the thing", "Fix it", "Board: x"}, "{summary} ({ticket})"},
		{"a colon later isn't an area", []string{"Fix the thing that broke: again", "Add x", "Make y work: now"}, "{summary} ({ticket})"},
		{"two words and scopes", []string{"CLI docs: x", "feat(ui): y", "Merge run AH: z"}, workflow.DefaultSubject},
	} {
		got, from := proposeSubject(tc.in)
		if got != tc.want || from == "" {
			t.Errorf("%s: %q %q", tc.name, got, from)
		}
	}
}

// fixtureRepos are repos connect proposes from (VAQ-349): a make repo with
// folder branches and area subjects, a package.json repo with run branches
// and plain subjects, a go.mod-only repo, and an empty one with no commit.
func fixtureRepos(t *testing.T) map[string]*gittest.R {
	t.Helper()
	mk := gittest.Repo(t)
	mk.Write("Makefile", ".PHONY: test lint\nGO := go\n\nbuild:\n\t$(GO) build ./...\n\ntest: build\n\t$(GO) test ./...\n\nlint:\n\tgolangci-lint run\n")
	mk.Commit("Build: a Makefile")
	mk.WriteCommit("a", "1", "Board: the first")
	mk.WriteCommit("b", "1", "Core: the second")
	for _, b := range []string{"feature/a", "feature/b", "fix/c"} {
		mk.Git("branch", b)
	}

	npm := gittest.Repo(t)
	npm.Write("package.json", `{"scripts": {"test": "vitest run", "lint": "eslint ."}}`)
	npm.Commit("Add package.json")
	npm.WriteCommit("a", "1", "Make it work")
	npm.WriteCommit("b", "1", "Tidy up")
	for _, b := range []string{"run-one", "run-two", "run-three"} {
		npm.Git("branch", b)
	}

	gomod := gittest.Repo(t)
	gomod.Write("go.mod", "module example.com/x\n\ngo 1.27\n")
	gomod.Commit("one")

	return map[string]*gittest.R{"make": mk, "npm": npm, "go": gomod, "empty": gittest.Repo(t)}
}

// VAQ-349: the proposal from each fixture repo, and the settings checker
// passes on what connect --yes writes from each.
func TestConnectProposalFromFixtureRepos(t *testing.T) {
	cliEnv(t)
	want := map[string]workflow.Proposal{
		"make":  {Gate: "make lint test", TicketBranch: "feature/{key}-{number}-{slug}", EpicBranch: "feature/{run}", Subject: workflow.DefaultSubject},
		"npm":   {Gate: "npm run lint && npm test", TicketBranch: workflow.DefaultTicketBranch, EpicBranch: "run-{run}", Subject: "{summary} ({ticket})"},
		"go":    {Gate: "go test ./...", TicketBranch: workflow.DefaultTicketBranch, EpicBranch: workflow.DefaultEpicBranch, Subject: workflow.DefaultSubject},
		"empty": {Gate: "", TicketBranch: workflow.DefaultTicketBranch, EpicBranch: workflow.DefaultEpicBranch, Subject: workflow.DefaultSubject},
	}
	for name, r := range fixtureRepos(t) {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(r.Dir)
			if err != nil {
				t.Fatal(err)
			}
			p := proposeSettings(t.Context(), gitread.New(), root)
			if p.Proposal != want[name] || p.GateFrom == "" || p.BranchFrom == "" || p.SubjectFrom == "" {
				t.Fatalf("%+v", p)
			}
			t.Chdir(root)
			out := mustCLI(t, "connect", "--yes")
			if !strings.Contains(out, "Wrote .vaquero/workflow.md: the proposed workflow settings.") || strings.Contains(out, "Write it?") {
				t.Fatalf("%s", out)
			}
			sets := filepath.Join(root, ".vaquero", "workflow.md")
			if code, out, errOut := cli(t, "workflow", "settings", "--check", sets); code != 0 {
				t.Fatalf("--check: %d %s %s\n%s", code, out, errOut, fileBytes(t, sets))
			}
			s, _ := workflow.ParseSettings(fileBytes(t, sets))
			gate := cmpOr(want[name].Gate, workflow.NoGate)
			if s.Gate != gate || s.TicketBranch != want[name].TicketBranch || s.EpicBranch != want[name].EpicBranch || s.CommitSubject != want[name].Subject {
				t.Fatalf("%+v", s)
			}
			if name == "empty" && !strings.Contains(out, "Gate: none found") {
				t.Fatalf("the empty repo's proposal doesn't say it found no gate:\n%s", out)
			}
		})
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// VAQ-349: on a terminal connect asks, writing on a yes and nothing on
// anything else; --yes writes without asking; --dry-run never writes or
// asks; without a terminal (or with --json) and without --yes it writes
// the other files, not the proposal, says so and exits 0.
func TestCLIConnectAsksBeforeWritingTheProposal(t *testing.T) {
	cliEnv(t)
	sets := func(root string) string { return filepath.Join(root, ".vaquero", "workflow.md") }
	terminal := func(t *testing.T, answer string) {
		old := connectAsks
		connectAsks = func() bool { return true }
		stdin = strings.NewReader(answer)
		t.Cleanup(func() { connectAsks, stdin = old, nil })
	}

	t.Run("yes on a terminal", func(t *testing.T) {
		_, root := connectRepo(t)
		t.Chdir(root)
		terminal(t, "Y\n")
		out := mustCLI(t, "connect")
		if !strings.Contains(out, "Proposed .vaquero/workflow.md") || !strings.Contains(out, "Write it? [y/N] ") || !strings.Contains(out, "Wrote .vaquero/workflow.md") {
			t.Fatalf("%s", out)
		}
		if strings.Index(out, "Write it?") > strings.Index(out, "Wrote .mcp.json") {
			t.Fatalf("asked after writing:\n%s", out)
		}
		fileBytes(t, sets(root))
	})
	for _, answer := range []string{"n\n", "\n", "", "sure\n"} {
		t.Run("no on a terminal "+strings.TrimSpace(answer), func(t *testing.T) {
			_, root := connectRepo(t)
			t.Chdir(root)
			terminal(t, answer)
			code, out, _ := cli(t, "connect")
			if code != 0 || !strings.Contains(out, "Write it? [y/N] ") || !strings.Contains(out, "Didn't write .vaquero/workflow.md.") || !strings.Contains(out, "Wrote .mcp.json") {
				t.Fatalf("%d %s", code, out)
			}
			assertNoFile(t, sets(root))
		})
	}
	t.Run("--yes", func(t *testing.T) {
		_, root := connectRepo(t)
		t.Chdir(root)
		terminal(t, "n\n")
		out := mustCLI(t, "connect", "--yes")
		if strings.Contains(out, "Write it?") || !strings.Contains(out, "Wrote .vaquero/workflow.md") {
			t.Fatalf("%s", out)
		}
		fileBytes(t, sets(root))
	})
	t.Run("--dry-run", func(t *testing.T) {
		_, root := connectRepo(t)
		t.Chdir(root)
		terminal(t, "y\n")
		out := mustCLI(t, "connect", "--dry-run", "--yes")
		if strings.Contains(out, "Write it?") || !strings.Contains(out, "Would write .vaquero/workflow.md: the proposed workflow settings.") || !strings.Contains(out, "Proposed .vaquero/workflow.md") {
			t.Fatalf("%s", out)
		}
		assertNoFile(t, filepath.Join(root, ".vaquero"))
	})
	t.Run("no terminal", func(t *testing.T) {
		_, root := connectRepo(t)
		t.Chdir(root)
		code, out, _ := cli(t, "connect")
		if code != 0 || strings.Contains(out, "Write it?") || !strings.Contains(out, "Didn't write .vaquero/workflow.md: there was no terminal to ask on. Run vaquero connect --yes to write it.") ||
			!strings.Contains(out, "Wrote .mcp.json") || strings.Contains(out, "Already connected.") {
			t.Fatalf("%d %s", code, out)
		}
		assertNoFile(t, sets(root))
		// Again: the other files are done, the proposal still waits.
		code, out, _ = cli(t, "connect")
		if code != 0 || !strings.Contains(out, "Didn't write .vaquero/workflow.md") || strings.Contains(out, "Already connected.") {
			t.Fatalf("%d %s", code, out)
		}
	})
	t.Run("--json", func(t *testing.T) {
		_, root := connectRepo(t)
		t.Chdir(root)
		terminal(t, "y\n")
		var res struct {
			Files []struct {
				Changed bool
				Skipped string
			}
			Proposal struct {
				Gate     string `json:"gate"`
				GateFrom string `json:"gate_from"`
				Text     string `json:"text"`
			}
		}
		out := mustCLI(t, "connect", "--json")
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if res.Files[2].Changed || res.Files[2].Skipped != "not asked" || !strings.HasPrefix(res.Proposal.Text, "# Workflow settings") || res.Proposal.GateFrom == "" {
			t.Fatalf("%+v", res)
		}
		assertNoFile(t, sets(root))
	})
}
