package procs

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The test binary plays three parts, chosen by VQ_PROCS_ROLE: the test
// starts a "harness", which starts a shell, which starts a "hook". The hook
// walks its own ancestry and prints it; the harness prints its pid and
// passes the hook's output on.
const roleEnv = "VQ_PROCS_ROLE"

func TestMain(m *testing.M) {
	switch os.Getenv(roleEnv) {
	case "harness":
		os.Exit(harness())
	case "hook":
		os.Exit(hook())
	}
	os.Exit(m.Run())
}

// harness starts the hook under a shell that can't exec it in place (the
// trailing ":" keeps the shell alive), as a harness runs a hook command.
func harness() int {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cmd := exec.Command("/bin/sh", "-c", `"$0"; :`, self)
	cmd.Env = append(os.Environ(), roleEnv+"=hook")
	out, err := cmd.Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "hook:", err)
		return 1
	}
	fmt.Printf("%d\n%s", os.Getpid(), out)
	return 0
}

func hook() int {
	pids, err := Ancestors(os.Getpid())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	b, _ := json.Marshal(pids)
	fmt.Println(string(b))
	return 0
}

// TestAncestorsFindTheHarness is the spike for ruling Y-R2: a process two
// levels below a harness finds the harness's pid among its ancestors.
func TestAncestorsFindTheHarness(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), roleEnv+"=harness")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("harness: %v", err)
	}
	lines := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)
	if len(lines) != 2 {
		t.Fatalf("harness printed %q", out)
	}
	harnessPID, err := strconv.Atoi(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	if harnessPID != cmd.Process.Pid {
		t.Fatalf("harness says pid %d, started as %d", harnessPID, cmd.Process.Pid)
	}
	var pids []int
	if err := json.Unmarshal([]byte(lines[1]), &pids); err != nil {
		t.Fatalf("hook printed %q: %v", lines[1], err)
	}
	// The hook's parent is the shell; the harness is next, then this test.
	if len(pids) < 3 {
		t.Fatalf("ancestors %v: want at least shell, harness and test", pids)
	}
	if pids[1] != harnessPID {
		t.Fatalf("ancestors %v: want harness %d second", pids, harnessPID)
	}
	if pids[2] != os.Getpid() {
		t.Fatalf("ancestors %v: want this test %d third", pids, os.Getpid())
	}
	if slices.Contains(pids, 1) || slices.Contains(pids, 0) {
		t.Fatalf("ancestors %v include init", pids)
	}
}

func TestAncestorsOfThisProcess(t *testing.T) {
	pids, err := Ancestors(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if len(pids) == 0 || pids[0] != os.Getppid() {
		t.Fatalf("ancestors %v: want parent %d first", pids, os.Getppid())
	}
}

func TestAncestorsOfNoProcess(t *testing.T) {
	if _, err := Ancestors(0); err == nil {
		t.Fatal("pid 0: no error")
	}
	if _, err := Ancestors(-4); err == nil {
		t.Fatal("pid -4: no error")
	}
	// A process that has exited and been reaped.
	cmd := exec.Command("/bin/sh", "-c", ":")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if got, err := Ancestors(cmd.Process.Pid); err == nil {
		t.Fatalf("exited pid %d: ancestors %v, no error", cmd.Process.Pid, got)
	}
}

// writeStat writes a fake /proc/{pid}/stat under root.
func writeStat(t *testing.T, root string, pid int, line string) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProcStatParent(t *testing.T) {
	root := t.TempDir()
	// A command name may hold spaces and parentheses: the parent is the
	// second field after the last ")".
	writeStat(t, root, 300, "300 (hook (x) y) S 200 300 300 0 -1 4194304\n")
	writeStat(t, root, 200, "200 (sh) S 100 200 200 0 -1\n")
	writeStat(t, root, 100, "100 (claude) S 1 100 100 0 -1\n")
	writeStat(t, root, 50, "50 (broken S\n")
	writeStat(t, root, 51, "51 (short) S\n")
	writeStat(t, root, 52, "52 (nan) S x 1\n")

	got, err := ancestorsWith(300, func(pid int) (int, error) { return procParent(root, pid) })
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{200, 100}; !slices.Equal(got, want) {
		t.Fatalf("ancestors %v, want %v", got, want)
	}
	for _, pid := range []int{50, 51, 52, 999} {
		if _, err := procParent(root, pid); err == nil {
			t.Errorf("pid %d: no error", pid)
		}
	}
}

func TestAncestorsStopAtLimitAndLoops(t *testing.T) {
	// A chain longer than MaxAncestors stops at the limit.
	got, err := ancestorsWith(1000, func(pid int) (int, error) { return pid - 1, nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != MaxAncestors || got[0] != 999 {
		t.Fatalf("long chain: %d entries starting %v", len(got), got[:1])
	}
	// A loop (a pid reused mid-walk) stops at the repeat.
	loop := map[int]int{10: 20, 20: 30, 30: 20}
	got, err = ancestorsWith(10, func(pid int) (int, error) { return loop[pid], nil })
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{20, 30}; !slices.Equal(got, want) {
		t.Fatalf("loop: %v, want %v", got, want)
	}
	// An ancestor that can't be read ends the walk without an error: it
	// may have exited meanwhile.
	got, err = ancestorsWith(10, func(pid int) (int, error) {
		if pid == 10 {
			return 20, nil
		}
		return 0, fmt.Errorf("gone")
	})
	if err != nil || !slices.Equal(got, []int{20}) {
		t.Fatalf("gone ancestor: %v, %v", got, err)
	}
	// The process itself unreadable is an error.
	if _, err := ancestorsWith(10, func(int) (int, error) { return 0, fmt.Errorf("gone") }); err == nil {
		t.Fatal("unreadable pid: no error")
	}
}
