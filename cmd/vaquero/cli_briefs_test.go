package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
)

// VAQ-344: vaquero brief show and save, as plan show and save are.
func TestCLIBriefShowAndSave(t *testing.T) {
	cliEnv(t)
	if code, _, errOut := cli(t, "brief", "show", "VAQ"); code != 1 || !strings.Contains(errOut, "VAQ has no brief.") {
		t.Fatalf("no brief: %d %q", code, errOut)
	}

	stdin = strings.NewReader("A tracker.\nFor agents.\n")
	t.Cleanup(func() { stdin = nil })
	if out := mustCLI(t, "brief", "save", "vaq", "-"); !strings.Contains(out, "Saved the brief for VAQ (revision 1).") {
		t.Fatalf("%q", out)
	}
	out := mustCLI(t, "brief", "show", "VAQ")
	if !strings.Contains(out, "VAQ brief · Revision 1") || !strings.Contains(out, "A tracker.\nFor agents.") {
		t.Fatalf("%q", out)
	}

	file := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(file, []byte("A tracker.\nFor agents, revised.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var b api.Brief
	if err := json.Unmarshal([]byte(mustCLI(t, "brief", "save", "VAQ", file, "--revision", "1", "--json")), &b); err != nil || b.Revision != 2 {
		t.Fatalf("%v %+v", err, b)
	}
	if out := mustCLI(t, "brief", "show", "VAQ", "--revision", "1"); !strings.Contains(out, "For agents.") || strings.Contains(out, "revised") {
		t.Fatalf("revision 1: %q", out)
	}

	// A save based on an old revision exits 3 and shows the brief as it is.
	stdin = strings.NewReader("Someone else's take.\n")
	code, out, errOut := cli(t, "brief", "save", "VAQ", "-", "--revision", "1")
	if code != 3 || !strings.Contains(errOut, "changed since you read it") || !strings.Contains(out, "For agents, revised.") || !strings.Contains(out, "Revision 2") {
		t.Fatalf("stale: %d %q %q", code, out, errOut)
	}
	for _, args := range [][]string{{"brief"}, {"brief", "save", "VAQ"}, {"brief", "show", "VAQ", "--revision", "0"}, {"brief", "edit", "VAQ"}} {
		if code, _, errOut := cli(t, args...); code != 2 || !strings.Contains(errOut, "usage") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
}
