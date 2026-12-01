package handlers_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
)

func TestMCPRuns(t *testing.T) {
	e, c, tok, repo := runsWorld(t)
	cs := mcpConnect(t, e, tok, "builder")
	call := func(tool string, args map[string]any) string {
		t.Helper()
		res, text := mcpCall(t, cs, tool, args)
		if res.IsError {
			t.Fatalf("%s: %s", tool, text)
		}
		return text
	}
	var run api.Run
	decode(t, call("create_run", map[string]any{"project": "VAQ", "name": "Run-M", "tickets": []string{"VAQ-1"}}), &run)
	if run.Name != "run-m" || run.CreatedBy != "builder" || len(run.Tickets) != 1 {
		t.Fatalf("%+v", run)
	}
	if want := c.API("GET", "/api/v1/projects/VAQ/runs/run-m", tok, nil).Body; call("get_run", map[string]any{"project": "VAQ", "name": "run-m"}) != want {
		t.Error("get_run differs from the API")
	}
	if want := c.API("GET", "/api/v1/projects/VAQ/runs", tok, nil).Body; call("list_runs", map[string]any{"project": "VAQ"}) != want {
		t.Error("list_runs differs from the API")
	}
	ticket(t, e, mustProject(t, e), core.TicketInput{Title: "Second"})
	decode(t, call("update_run", map[string]any{"project": "VAQ", "name": "RUN-M", "add": []string{"VAQ-2"}, "branch": "run-n"}), &run)
	if len(run.Tickets) != 2 || run.Branch != "run-n" {
		t.Fatalf("%+v", run)
	}
	decode(t, call("update_run", map[string]any{"project": "VAQ", "name": "run-m", "remove": []string{"VAQ-2"}, "branch": "run-m"}), &run)
	if len(run.Tickets) != 1 || run.Branch != "run-m" {
		t.Fatalf("%+v", run)
	}
	for _, b := range []string{"main", "refs/heads/main"} {
		if res, text := mcpCall(t, cs, "create_run", map[string]any{"project": "VAQ", "name": "run-z", "branch": b}); !res.IsError || !strings.Contains(text, "A run needs its own branch, not main.") {
			t.Fatalf("create_run on %s: %v %s", b, res.IsError, text)
		}
		if res, text := mcpCall(t, cs, "update_run", map[string]any{"project": "VAQ", "name": "run-m", "branch": b}); !res.IsError || !strings.Contains(text, "A run needs its own branch, not main.") {
			t.Fatalf("update_run on %s: %v %s", b, res.IsError, text)
		}
	}
	if res, text := mcpCall(t, cs, "get_run", map[string]any{"project": "VAQ", "name": "nope"}); !res.IsError {
		t.Fatalf("unknown run: %s", text)
	}

	// ask_decision takes run, runs and tag.
	var m api.Decision
	decode(t, call("ask_decision", map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "run-m", "question": "Merge?"}), &m)
	if m.Head != repo.Rev("run-m") || m.Run != "run-m" {
		t.Fatalf("%+v", m)
	}
	res, text := mcpCall(t, cs, "ask_decision", map[string]any{"project": "VAQ", "kind": "approval", "subject": "release", "tag": "v0.1.11", "runs": []string{"run-m"}, "question": "Release?"})
	if !res.IsError {
		t.Fatalf("an unmerged run was released: %s", text)
	}
}
