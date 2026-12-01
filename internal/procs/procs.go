// Package procs reads a process's ancestry, so a hook or a vaquero command
// run inside an agent's session can name that session (ruling Y-R2): it
// sends its ancestors' pids and the server matches them to a live session's
// harness pid. It never runs a program: darwin asks sysctl
// (kern.proc.pid.{pid}), linux reads /proc/{pid}/stat.
//
// Ancestors(pid) is the chain; the client sends it as the Vaquero-Ancestors
// header.
package procs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MaxAncestors is the most pids Ancestors returns.
const MaxAncestors = 64

// ErrUnsupported is Ancestors on a platform it can't read.
var ErrUnsupported = errors.New("process ancestry isn't available on this platform")

// Ancestors is pid's parent, grandparent and so on, nearest first, up to
// but not including pid 1 (or 0), at most MaxAncestors. pid itself must be
// readable; an ancestor that can't be read (it exited meanwhile) ends the
// list without an error.
func Ancestors(pid int) ([]int, error) {
	return ancestorsWith(pid, parent)
}

func ancestorsWith(pid int, parentOf func(int) (int, error)) ([]int, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("no process %d", pid)
	}
	p, err := parentOf(pid)
	if err != nil {
		return nil, fmt.Errorf("parent of %d: %w", pid, err)
	}
	seen := map[int]bool{pid: true}
	var out []int
	for p > 1 && !seen[p] && len(out) < MaxAncestors {
		out = append(out, p)
		seen[p] = true
		if p, err = parentOf(p); err != nil {
			break
		}
	}
	return out, nil
}

// procParent reads pid's parent from {root}/{pid}/stat, Linux's format:
// "pid (comm) state ppid …", where comm may hold spaces and parentheses,
// so the fields are counted from the last ")". Kept free of build tags so
// its test runs everywhere.
func procParent(root string, pid int) (int, error) {
	b, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, fmt.Errorf("stat of %d: no command name", pid)
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return 0, fmt.Errorf("stat of %d: too short", pid)
	}
	ppid, err := strconv.Atoi(f[1])
	if err != nil {
		return 0, fmt.Errorf("stat of %d: parent %q", pid, f[1])
	}
	return ppid, nil
}
