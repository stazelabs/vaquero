package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
)

func TestCriteriaCLI(t *testing.T) {
	e := cliEnv(t)
	p, err := e.Deps.R.GetProjectByKey(context.Background(), "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	body := "## Acceptance criteria\n\n- Exports include attachments\n- Imports keep ids\n  Given an export\n  When it is imported\n  Then the ids are the same\n"
	if _, err := e.Deps.Core.CreateTicket(context.Background(), e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "Export", Body: body}); err != nil {
		t.Fatal(err)
	}

	out := mustCLI(t, "criteria", "vaq-1")
	for _, want := range []string{"AC-1", "open", "Exports include attachments", "AC-2", "Imports keep ids"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list lacks %q: %q", want, out)
		}
	}
	if code, _, errOut := cli(t, "criterion", "met", "VAQ-1", "AC-1"); code != 1 || !strings.Contains(errOut, "Add evidence: a test, a commit, a review or a note.") {
		t.Fatalf("no evidence: %d %q", code, errOut)
	}
	out = mustCLI(t, "criterion", "met", "VAQ-1", "ac-1", "--test", "pkg/a_test.go:TestA", "--commit", "abcdef1", "--note", "By hand.", "--note", "And again.")
	if !strings.Contains(out, "AC-1 on VAQ-1 is met.") {
		t.Fatalf("met: %q", out)
	}
	out = mustCLI(t, "criteria", "VAQ-1")
	for _, want := range []string{"met", "test pkg/a_test.go:TestA (No repository set.)", "commit abcdef1 (No repository set.)", "note By hand.", "note And again."} {
		if !strings.Contains(out, want) {
			t.Fatalf("after met, lacks %q: %q", want, out)
		}
	}
	var cs []api.Criterion
	if err := json.Unmarshal([]byte(mustCLI(t, "criteria", "VAQ-1", "--json")), &cs); err != nil || len(cs) != 2 || len(cs[0].Evidence) != 4 {
		t.Fatalf("json: %v %+v", err, cs)
	}
	if out := mustCLI(t, "criterion", "reopen", "VAQ-1", "AC-1", "--note", "Wrong test."); !strings.Contains(out, "AC-1 on VAQ-1 is open.") {
		t.Fatalf("reopen: %q", out)
	}
	if code, _, errOut := cli(t, "criterion", "waive", "VAQ-1", "AC-2"); code != 1 || !strings.Contains(errOut, "Say why in a note.") {
		t.Fatalf("waive, no note: %d %q", code, errOut)
	}
	if out := mustCLI(t, "criterion", "waive", "VAQ-1", "AC-2", "--note", "Later."); !strings.Contains(out, "AC-2 on VAQ-1 is waived.") {
		t.Fatalf("waive: %q", out)
	}
	if code, _, errOut := cli(t, "criterion", "waive", "VAQ-1", "AC-2", "--agent", "builder", "--note", "x"); code != 1 || !strings.Contains(errOut, "Only the owner waives a criterion.") {
		t.Fatalf("agent waives: %d %q", code, errOut)
	}
	if code, _, errOut := cli(t, "criterion", "reopen", "VAQ-1", "AC-9"); code != 1 || !strings.Contains(errOut, "No criterion AC-9 on VAQ-1.") {
		t.Fatalf("missing: %d %q", code, errOut)
	}
	for _, args := range [][]string{{"criteria"}, {"criteria", "VAQ-1", "x"}, {"criterion"}, {"criterion", "met", "VAQ-1"}, {"criterion", "close", "VAQ-1", "AC-1"},
		{"criterion", "reopen", "VAQ-1", "AC-1", "--test", "a:B"}, {"criterion", "waive", "VAQ-1", "AC-1", "--commit", "abcdef1"},
		{"criterion", "waive", "VAQ-1", "AC-1", "--note", "a", "--note", "b"}} {
		if code, _, errOut := cli(t, args...); code != 2 || !strings.Contains(errOut, "usage") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
}

// A move with open criteria passes the warning on.
func TestMoveWarnsOnOpenCriteriaCLI(t *testing.T) {
	e := cliEnv(t)
	p, _ := e.Deps.R.GetProjectByKey(context.Background(), "VAQ")
	if _, err := e.Deps.Core.CreateTicket(context.Background(), e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "Export", Body: "## Acceptance criteria\n\n- One\n- Two\n"}); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := cli(t, "ticket", "move", "VAQ-1", "Done")
	if code != 0 || !strings.Contains(errOut, "vaquero: warning: 2 of 2 acceptance criteria aren't met.") {
		t.Fatalf("%d %q", code, errOut)
	}
}
