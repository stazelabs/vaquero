package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// VAQ-105: audit record prints its line, "-" reads the note from standard
// input, audits lists the four kinds with "never" for those without a
// record, and --kind adds the history.
func TestCLIAudits(t *testing.T) {
	cliEnv(t)
	mustCLI(t, "ticket", "new", "VAQ", "Found")
	mustCLI(t, "ticket", "new", "VAQ", "Found too")

	out := mustCLI(t, "audits", "VAQ")
	if strings.Count(out, "never") != 4 || !strings.Contains(out, "AUDIT") || !strings.Contains(out, "RUNS SINCE") {
		t.Fatalf("never:\n%s", out)
	}

	if out := mustCLI(t, "audit", "record", "VAQ", "hygiene", "--commit", "ABCDEF1234", "--ticket", "VAQ-1", "--ticket", "vaq-2", "--agent", "builder"); strings.TrimSpace(out) != "Recorded the hygiene audit of VAQ." {
		t.Fatalf("%q", out)
	}
	stdin = strings.NewReader("Read the lot\nsecond line\n")
	defer func() { stdin = nil }()
	if out := mustCLI(t, "audit", "record", "VAQ", "qa", "--note", "-"); strings.TrimSpace(out) != "Recorded the qa audit of VAQ." {
		t.Fatalf("stdin: %q", out)
	}

	out = mustCLI(t, "audits", "VAQ")
	if strings.Count(out, "never") != 2 || !strings.Contains(out, "Hygiene") || !strings.Contains(out, "builder") || !strings.Contains(out, "abcdef1") {
		t.Fatalf("list:\n%s", out)
	}
	out = mustCLI(t, "audits", "VAQ", "--kind", "qa", "--limit", "5")
	if !strings.Contains(out, "AT") || !strings.Contains(out, "COMMIT") || !strings.Contains(out, "TICKETS") {
		t.Fatalf("history:\n%s", out)
	}
	var got struct {
		Kinds   []struct{ Kind string }
		History []struct{ Note string }
	}
	if err := json.Unmarshal([]byte(mustCLI(t, "audits", "VAQ", "--kind", "qa", "--json")), &got); err != nil || len(got.Kinds) != 4 || len(got.History) != 1 || got.History[0].Note != "Read the lot\nsecond line" {
		t.Fatalf("json: %v %+v", err, got)
	}

	if code, _, errOut := cli(t, "audit", "record", "VAQ", "lint"); code != 1 || !strings.Contains(errOut, "Choose an audit kind: qa, hygiene, continuity or docs.") {
		t.Fatalf("bad kind: %d %q", code, errOut)
	}
	for _, args := range [][]string{{"audit"}, {"audit", "record", "VAQ"}, {"audit", "show", "VAQ", "qa"}, {"audits"}, {"audit", "record", "VAQ", "qa", "--limit", "3"}, {"audits", "VAQ", "--commit", "abc1234"}} {
		if code, _, _ := cli(t, args...); code != 2 {
			t.Fatalf("%v: %d", args, code)
		}
	}
}
