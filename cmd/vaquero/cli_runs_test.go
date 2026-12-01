package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

func TestCLIRuns(t *testing.T) {
	e := cliEnv(t)
	repo := gittest.Repo(t)
	repo.WriteCommit("a.md", "a", "first")
	for _, b := range []string{"run-w", "run-x"} {
		repo.Branch(b)
		repo.WriteCommit(b+".md", b, "work")
		repo.Checkout("main")
	}
	mustCLI(t, "project", "edit", "VAQ", "--repo", repo.Dir)
	mustCLI(t, "ticket", "new", "VAQ", "One")
	mustCLI(t, "ticket", "new", "VAQ", "Two")

	if out := mustCLI(t, "runs", "VAQ"); strings.TrimSpace(out) != "No runs yet." {
		t.Fatalf("%q", out)
	}
	if out := mustCLI(t, "run", "new", "VAQ", "Run-W", "VAQ-1"); strings.TrimSpace(out) != "Made run-w." {
		t.Fatalf("%q", out)
	}
	if out := mustCLI(t, "run", "edit", "VAQ", "run-w", "--add", "vaq-2", "--branch", "run-x"); strings.TrimSpace(out) != "Changed run-w." {
		t.Fatalf("%q", out)
	}
	for _, args := range [][]string{{"run", "new", "VAQ", "run-z", "--branch", "main"}, {"run", "edit", "VAQ", "run-w", "--branch", "refs/heads/main"}} {
		if code, _, errOut := cli(t, args...); code == 0 || !strings.Contains(errOut, "A run needs its own branch, not main.") {
			t.Errorf("%v: exit %d, %q", args, code, errOut)
		}
	}
	show := mustCLI(t, "run", "show", "VAQ", "RUN-W")
	for _, want := range []string{"run-w", "Working", "Branch: run-x", "VAQ-1", "VAQ-2", "One", "In progress"} {
		if !strings.Contains(show, want) {
			t.Errorf("show lacks %q:\n%s", want, show)
		}
	}
	if out := mustCLI(t, "run", "edit", "VAQ", "run-w", "--remove", "VAQ-2", "--branch", "run-w"); strings.TrimSpace(out) != "Changed run-w." {
		t.Fatalf("%q", out)
	}
	list := mustCLI(t, "runs", "VAQ")
	for _, want := range []string{"NAME", "STATE", "TICKETS", "BRANCH", "run-w", "Working", "1"} {
		if !strings.Contains(list, want) {
			t.Errorf("runs lacks %q:\n%s", want, list)
		}
	}
	var run api.Run
	if err := json.Unmarshal([]byte(mustCLI(t, "run", "show", "VAQ", "run-w", "--json")), &run); err != nil || run.Name != "run-w" || len(run.Tickets) != 1 {
		t.Fatalf("%v %+v", err, run)
	}
	// ticket show names the run.
	if out := mustCLI(t, "ticket", "show", "VAQ-1"); !strings.Contains(out, "Run: run-w") {
		t.Errorf("ticket show lacks the run:\n%s", out)
	}
	if out := mustCLI(t, "ticket", "show", "VAQ-2"); strings.Contains(out, "Run:") {
		t.Errorf("a ticket in no run shows one:\n%s", out)
	}

	// A flag a verb doesn't take is a usage error; refusals exit 1.
	if code, _, errOut := cli(t, "run", "new", "VAQ", "run-q", "--add", "VAQ-2"); code != 2 || !strings.Contains(errOut, "new doesn't take --add") {
		t.Errorf("%d %s", code, errOut)
	}
	if code, _, errOut := cli(t, "run", "new", "VAQ", "run-w"); code != 1 || !strings.Contains(errOut, "There's already a run called run-w.") {
		t.Errorf("%d %s", code, errOut)
	}

	// A merge approval: decision show prints the run and its head.
	id := strings.TrimSpace(mustCLI(t, "decision", "ask", "VAQ", "Merge run-w?", "--approval", "merge", "--run", "run-w"))
	show = mustCLI(t, "decision", "show", id)
	if want := "Run: run-w at " + repo.Rev("run-w")[:7]; !strings.Contains(show, want) {
		t.Errorf("decision show lacks %q:\n%s", want, show)
	}
	if code, _, errOut := cli(t, "run", "delete", "VAQ", "run-w"); code != 1 || !strings.Contains(errOut, "Withdraw run-w's merge approval first.") {
		t.Errorf("%d %s", code, errOut)
	}
	mustCLI(t, "decision", "withdraw", id)

	// A release approval covers merged runs: --run repeated, --tag.
	p, err := e.Deps.R.GetProjectByKey(context.Background(), "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	owner := e.Deps.Actor.ID
	if _, err := e.Deps.Core.CreateRun(context.Background(), owner, p.ID, core.RunInput{Name: "run-x", Branch: "run-x"}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"run-w", "run-x"} {
		m := strings.TrimSpace(mustCLI(t, "decision", "ask", "VAQ", "Merge "+n+"?", "--approval", "merge", "--run", n))
		mustCLI(t, "decision", "answer", m, "Approve")
		repo.Checkout("main")
		repo.Merge(n, "Merge "+n)
	}
	if n, err := e.Deps.Core.FollowRuns(context.Background()); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	rel := strings.TrimSpace(mustCLI(t, "decision", "ask", "VAQ", "Release v0.1.11?", "--approval", "release", "--tag", "v0.1.11", "--run", "run-w", "--run", "run-x"))
	show = mustCLI(t, "decision", "show", rel)
	if !strings.Contains(show, "Release: v0.1.11 covers run-w, run-x") {
		t.Errorf("decision show lacks the release:\n%s", show)
	}
	if code, _, errOut := cli(t, "run", "delete", "VAQ", "run-w"); code != 1 || !strings.Contains(errOut, "run-w is merged; it stays.") {
		t.Errorf("%d %s", code, errOut)
	}

}

func TestCLIRunDelete(t *testing.T) {
	cliEnv(t)
	mustCLI(t, "run", "new", "VAQ", "run-z")
	if out := mustCLI(t, "run", "delete", "VAQ", "Run-Z"); strings.TrimSpace(out) != "Removed run-z." {
		t.Fatalf("%q", out)
	}
	if code, _, _ := cli(t, "run", "show", "VAQ", "run-z"); code != 1 {
		t.Fatalf("exit %d", code)
	}
}

// VAQ-327: the CLI shows core's refusal of a format character.
func TestCLIRefusesFormatCharacters(t *testing.T) {
	cliEnv(t)
	if code, _, errOut := cli(t, "ticket", "new", "VAQ", "x\u202ey"); code == 0 || !strings.Contains(errOut, "Remove the hidden control characters.") {
		t.Errorf("exit %d, %q", code, errOut)
	}
}
