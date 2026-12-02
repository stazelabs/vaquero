package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
)

// VAQ-345: decision ask --assumed and rule --found, then vaquero trail,
// with --kind.
func TestCLITrail(t *testing.T) {
	cliEnv(t)
	if out := mustCLI(t, "trail", "VAQ"); strings.Count(out, "\n") != 1 || !strings.Contains(out, "WHEN") {
		t.Fatalf("an empty trail: %q", out)
	}
	var d api.Decision
	if err := json.Unmarshal([]byte(mustCLI(t, "decision", "ask", "VAQ", "Assumed: one SQLite file.", "--assumed", "--source", "brief rev 1", "--agent", "claude", "--json")), &d); err != nil {
		t.Fatal(err)
	}
	if d.Basis != "assumed" || d.Source != "brief rev 1" {
		t.Fatalf("%+v", d)
	}
	if out := mustCLI(t, "decision", "show", d.ID); !strings.Contains(out, "Assumed, written in brief rev 1") {
		t.Fatalf("%q", out)
	}
	if err := json.Unmarshal([]byte(mustCLI(t, "decision", "rule", "VAQ", "Which licence?", "Apache 2.0", "--found", "LICENSE", "--agent", "claude", "--json")), &d); err != nil {
		t.Fatal(err)
	}
	if d.Basis != "found" || d.Source != "LICENSE" || d.Answer != "Apache 2.0" {
		t.Fatalf("%+v", d)
	}
	if out := mustCLI(t, "decision", "show", d.ID); !strings.Contains(out, "Found in LICENSE") {
		t.Fatalf("%q", out)
	}
	out := mustCLI(t, "trail", "vaq")
	for _, want := range []string{"found", "Which licence?", "Apache 2.0", "claude, from LICENSE", "assumed", "Assumed: one SQLite file.", "claude, in brief rev 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("trail lacks %q: %s", want, out)
		}
	}
	if i, j := strings.Index(out, "Assumed: one"), strings.Index(out, "Which licence?"); i < 0 || j < i {
		t.Errorf("not oldest first: %s", out)
	}
	var es []api.TrailEntry
	if err := json.Unmarshal([]byte(mustCLI(t, "trail", "VAQ", "--kind", "assumed", "--json")), &es); err != nil || len(es) != 1 || es[0].Kind != "assumed" {
		t.Fatalf("%v %+v", err, es)
	}
	if code, _, errOut := cli(t, "trail", "VAQ", "--kind", "nope"); code != 1 || !strings.Contains(errOut, "No kind nope") {
		t.Errorf("%d %q", code, errOut)
	}
	for _, args := range [][]string{{"trail"}, {"decision", "ask", "VAQ", "Q?", "--source", "x"}, {"decision", "ask", "VAQ", "Q?", "--found", "x"}, {"decision", "rule", "VAQ", "Q?", "A", "--assumed"}} {
		if code, _, errOut := cli(t, args...); code != 2 || !strings.Contains(errOut, "usage") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
}
