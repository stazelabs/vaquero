package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-346: worklog next writes a next line, worklog list marks it, and
// vaquero stopped prints where the project stopped, in the page's shape.
func TestCLIStopped(t *testing.T) {
	e := cliEnv(t)
	if out := mustCLI(t, "stopped", "VAQ"); !strings.HasPrefix(out, "Still active: the last change was ") ||
		!strings.Contains(out, "In progress   Nothing\n") || !strings.Contains(out, "Next          Nothing ready\n") ||
		!strings.Contains(out, "Unanswered    None\n") || !strings.Contains(out, "Assumed       None\n") || strings.Contains(out, "Unmerged") {
		t.Fatalf("a new project:\n%s", out)
	}
	mustCLI(t, "ticket", "new", "VAQ", "Import from CSV", "--status", "In progress")
	mustCLI(t, "ticket", "new", "VAQ", "Export")
	mustCLI(t, "ticket", "new", "VAQ", "Docs")
	mustCLI(t, "worklog", "new", "VAQ-1", "Parser done, dedupe not started.", "--agent", "claude")
	if out := mustCLI(t, "worklog", "next", "VAQ-1", "Dedupe next.", "--agent", "claude"); strings.TrimSpace(out) != "Next line set on VAQ-1." {
		t.Fatalf("%q", out)
	}
	stdin = strings.NewReader("Then the docs.\n")
	defer func() { stdin = nil }()
	mustCLI(t, "worklog", "next", "VAQ-1", "-", "--agent", "claude")
	out := mustCLI(t, "worklog", "list", "VAQ-1")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "Next: Then the docs.") || !strings.Contains(lines[1], "Next: Dedupe next.") || strings.Contains(lines[2], "Next:") {
		t.Fatalf("list:\n%s", out)
	}
	var wl api.WorkLog
	if err := json.Unmarshal([]byte(mustCLI(t, "worklog", "list", "VAQ-1", "--json")), &wl); err != nil || !wl.Entries[0].Next || wl.Entries[2].Next {
		t.Fatalf("%v %+v", err, wl)
	}
	mustCLI(t, "decision", "ask", "VAQ", "Keep SQLite or move to Postgres?", "--option", "SQLite", "--option", "Postgres", "--agent", "claude")
	mustCLI(t, "decision", "ask", "VAQ", "Assumed: UTF-8.", "--assumed", "--agent", "claude")
	mustCLI(t, "run", "new", "VAQ", "run-a", "--branch", "vaq-1")

	e.SetClock(webtest.Start.Add(4 * 24 * time.Hour))
	day := webtest.Start.UTC().Format("Jan 2, 2006")
	want := "Stopped " + day + ", mid-task.\n" +
		"In progress   VAQ-1 Import from CSV — “Parser done, dedupe not started.” (claude, " + day + ")\n" +
		"              Next: “Then the docs.” (claude, " + day + ")\n" +
		"Next          VAQ-2 Export, then VAQ-3\n" +
		"Unanswered    1 question: “Keep SQLite or move to Postgres?”\n" +
		"Assumed       1 still unconfirmed\n" +
		"Unmerged      run-a, branch vaq-1\n"
	if out := mustCLI(t, "stopped", "vaq"); out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	var st api.Stopped
	if err := json.Unmarshal([]byte(mustCLI(t, "stopped", "VAQ", "--json")), &st); err != nil || !st.Idle || len(st.Runs) != 1 || st.Runs[0].CommitsPastMain != nil {
		t.Fatalf("%v %+v", err, st)
	}
	if code, _, errOut := cli(t, "stopped"); code != 2 || !strings.Contains(errOut, "usage") {
		t.Fatalf("%d %q", code, errOut)
	}
	if code, _, _ := cli(t, "stopped", "NOPE"); code != 1 {
		t.Fatalf("unknown project: %d", code)
	}
}

// Review of run AH: the question count and the list are two reads, so a
// question answered between them leaves the list short; the text still
// prints.
func TestStoppedTextShortQuestionList(t *testing.T) {
	got := stoppedText(api.Stopped{Questions: 2})
	if !strings.Contains(got, "2 open") {
		t.Fatalf("%q", got)
	}
}
