package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// VAQ-182: worklog new then list round-trip; "-" reads standard input;
// the list is newest first, one line each, the first line cut to 80.
func TestCLIWorklog(t *testing.T) {
	cliEnv(t)
	mustCLI(t, "ticket", "new", "VAQ", "Log me")
	if out := mustCLI(t, "worklog", "new", "VAQ-1", "Read the board code.", "--agent", "builder"); strings.TrimSpace(out) != "Logged on VAQ-1." {
		t.Fatalf("%q", out)
	}
	stdin = strings.NewReader("Second entry\nwith a second line\n")
	defer func() { stdin = nil }()
	if out := mustCLI(t, "worklog", "new", "VAQ-1", "-"); strings.TrimSpace(out) != "Logged on VAQ-1." {
		t.Fatalf("stdin: %q", out)
	}
	long := strings.Repeat("y", 100)
	mustCLI(t, "worklog", "new", "VAQ-1", long)

	out := mustCLI(t, "worklog", "list", "VAQ-1")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("list:\n%s", out)
	}
	if !strings.Contains(lines[0], strings.Repeat("y", 80)) || strings.Contains(lines[0], strings.Repeat("y", 81)) {
		t.Errorf("not cut to 80: %q", lines[0])
	}
	if !strings.Contains(lines[1], "Second entry") || strings.Contains(lines[1], "second line") {
		t.Errorf("first line only: %q", lines[1])
	}
	if !strings.Contains(lines[2], "builder") || !strings.Contains(lines[2], "Read the board code.") {
		t.Errorf("author: %q", lines[2])
	}

	var got struct {
		Entries []struct{ Author, Body string }
	}
	if err := json.Unmarshal([]byte(mustCLI(t, "worklog", "list", "VAQ-1", "--json")), &got); err != nil || len(got.Entries) != 3 {
		t.Fatalf("json: %v %+v", err, got)
	}
	if !strings.Contains(mustCLI(t, "worklog", "list", "VAQ-1", "--json"), "with a second line") {
		t.Error("json should carry the whole body")
	}

	if code, _, errOut := cli(t, "worklog", "new", "VAQ-1", "   "); code == 0 || !strings.Contains(errOut, "Write what was done.") {
		t.Fatalf("blank: %d %q", code, errOut)
	}
	if code, _, _ := cli(t, "worklog"); code != 2 {
		t.Fatalf("no verb: %d", code)
	}
}
