package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/workflow"
)

// What vaquero connect proposes a repository's workflow settings from
// (VAQ-349), when it has no .vaquero/workflow.md: the gate from the
// Makefile's targets, else package.json's scripts, else go.mod (files
// read, never run); the branch patterns from the last proposeBranches
// branch names and the commit subject from main's last proposeSubjects
// subjects, both read through gitread. Too little to go by, or no shape
// most of them share, takes the template's example.
const (
	proposeBranches = 50
	proposeSubjects = 50
	// proposeAtLeast is the fewest branches or subjects a pattern is read
	// from.
	proposeAtLeast = 3
	// maxProposeFile bounds a Makefile or package.json read.
	maxProposeFile = 1 << 20
)

// settingsProposal is the proposal and, for each part, where it came from.
type settingsProposal struct {
	workflow.Proposal
	GateFrom, BranchFrom, SubjectFrom string
}

// connectAsks says whether connect can ask on a terminal: standard input
// is one (the test seam stdin never is). A variable so tests can answer.
var connectAsks = func() bool { return stdin == nil && isTerminal(int(os.Stdin.Fd())) }

// proposeSettings reads root (the main checkout) for its proposal. A git
// read that fails leaves the template's examples: the proposal never stops
// connect.
func proposeSettings(ctx context.Context, repos *gitread.Repos, root string) settingsProposal {
	var p settingsProposal
	p.Gate, p.GateFrom = proposeGate(root)
	var branches, subjects []string
	if g := openMain(ctx, repos, root); g != nil {
		branches, _ = g.RecentBranches(ctx, proposeBranches)
		subjects, _ = g.RecentSubjects(ctx, proposeSubjects)
	}
	p.TicketBranch, p.EpicBranch, p.BranchFrom = proposeBranchPatterns(branches)
	p.Subject, p.SubjectFrom = proposeSubject(subjects)
	return p
}

// openMain opens root with main as its main branch, or master when the
// repo has master and no main; nil when it can't be read.
func openMain(ctx context.Context, repos *gitread.Repos, root string) *gitread.Repo {
	g, err := repos.Open(ctx, root, "main", "")
	if err != nil {
		return nil
	}
	if _, err := g.BranchHead(ctx, "main"); errors.Is(err, gitread.ErrNoRev) {
		if _, err := g.BranchHead(ctx, "master"); err == nil {
			if m, err := repos.Open(ctx, root, "master", ""); err == nil {
				return m
			}
		}
	}
	return g
}

// readProposeFile reads a regular file at root/name, named in exactly that
// case (on a filesystem that ignores case, Makefile isn't makefile), at
// most maxProposeFile bytes; a link or anything else is none.
func readProposeFile(root, name string) ([]byte, bool) {
	ents, err := os.ReadDir(root)
	if err != nil || !slices.ContainsFunc(ents, func(e os.DirEntry) bool { return e.Name() == name }) {
		return nil, false
	}
	path := filepath.Join(root, name)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxProposeFile))
	return b, err == nil
}

// gateTargets are the make targets a gate runs, in the order it runs them.
var gateTargets = []string{"vet", "lint", "test", "check"}

// proposeGate is the gate command and where it came from; "" and why not
// when nothing was found.
func proposeGate(root string) (string, string) {
	// GNU make's own order.
	for _, name := range []string{"GNUmakefile", "makefile", "Makefile"} {
		b, ok := readProposeFile(root, name)
		if !ok {
			continue
		}
		have := makeTargets(string(b))
		var found []string
		for _, t := range gateTargets {
			if have[t] {
				found = append(found, t)
			}
		}
		if len(found) > 0 {
			return "make " + strings.Join(found, " "), "from the " + name + "'s " + andList(found) + " " + plural(len(found), "target")
		}
		break
	}
	if b, ok := readProposeFile(root, "package.json"); ok {
		if cmd, found := npmGate(b); cmd != "" {
			return cmd, "from package.json's " + andList(found) + " " + plural(len(found), "script")
		}
	}
	if _, ok := readProposeFile(root, "go.mod"); ok {
		return "go test ./...", "from go.mod"
	}
	return "", "none found (no Makefile target vet, lint, test or check, no package.json script lint, check or test, and no go.mod), so it fails until you put the command that must pass in its place"
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// makeTargets is the names a Makefile's rules define: a line at the
// margin, names then a colon (or two), not a variable assignment
// (=, :=, ::=, ?=, += or != before or after the colon). Recipes, comments
// and special targets (.PHONY) are no rule here.
func makeTargets(src string) map[string]bool {
	names := map[string]bool{}
	for line := range strings.SplitSeq(src, "\n") {
		if line == "" || line[0] == '\t' || line[0] == ' ' || line[0] == '#' {
			continue
		}
		before, after, ok := strings.Cut(line, ":")
		if !ok || strings.ContainsAny(before, "=$") {
			continue
		}
		after = strings.TrimPrefix(after, ":")
		if strings.HasPrefix(after, "=") || strings.HasPrefix(after, ":=") {
			continue
		}
		for n := range strings.FieldsSeq(before) {
			if !strings.HasPrefix(n, ".") {
				names[n] = true
			}
		}
	}
	return names
}

// npmScripts are the package.json scripts a gate runs, in order, with the
// command that runs each.
var npmScripts = []struct{ name, run string }{
	{"lint", "npm run lint"},
	{"check", "npm run check"},
	{"test", "npm test"},
}

// npmGate is the gate from package.json's scripts and the scripts found;
// npm init's placeholder test ("no test specified") is no test.
func npmGate(b []byte) (string, []string) {
	var pkg struct {
		Scripts map[string]any `json:"scripts"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return "", nil
	}
	var runs, found []string
	for _, s := range npmScripts {
		v, ok := pkg.Scripts[s.name].(string)
		if !ok || strings.TrimSpace(v) == "" || (s.name == "test" && strings.Contains(v, "no test specified")) {
			continue
		}
		runs = append(runs, s.run)
		found = append(found, s.name)
	}
	return strings.Join(runs, " && "), found
}

var (
	// keyBranchRE is a branch named for a ticket, such as vaq-12-fix: the
	// template's own ticket pattern, so no prefix.
	keyBranchRE = regexp.MustCompile(`^[A-Za-z]+-[0-9]+(-|$)`)
	slashPrefix = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*/`)
	dashPrefix  = regexp.MustCompile(`^[A-Za-z]+-`)
	// areaRE is a subject starting with an area of one or two words and
	// a colon, such as "Board: ...", "CLI docs: ..." or "feat(ui): ...".
	areaRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._/()-]{0,29}( [A-Za-z0-9._/()-]{1,30})?: \S`)
)

// branchPrefix is what a branch name starts with: its first folder
// (feature/) or its first word and a hyphen (run-), "" for a ticket's
// key-number name or none.
func branchPrefix(name string) string {
	if p := slashPrefix.FindString(name); p != "" {
		return p
	}
	if strings.Contains(name, "/") || keyBranchRE.MatchString(name) {
		return ""
	}
	return dashPrefix.FindString(name)
}

// proposeBranchPatterns is the ticket and epic branch patterns from the
// recent branch names: when more than half start with one prefix, both
// patterns start with it (an epic's alone when the prefix names runs or
// epics), else the template's examples.
func proposeBranchPatterns(names []string) (ticket, epic, from string) {
	ticket, epic = workflow.DefaultTicketBranch, workflow.DefaultEpicBranch
	if len(names) < proposeAtLeast {
		return ticket, epic, "the template's examples; too few branches to go by"
	}
	counts := map[string]int{}
	best := ""
	for _, n := range names {
		p := branchPrefix(n)
		if p == "" {
			continue
		}
		counts[p]++
		if counts[p] > counts[best] || (counts[p] == counts[best] && p < best) {
			best = p
		}
	}
	if best == "" || counts[best]*2 <= len(names) {
		return ticket, epic, fmt.Sprintf("the template's examples; no prefix most of the last %d branches share", len(names))
	}
	from = fmt.Sprintf("from the last %d branches, %d of which start %s", len(names), counts[best], best)
	switch strings.ToLower(strings.TrimRight(best, "-/")) {
	case "run", "runs", "epic", "epics":
		return ticket, best + "{run}", from
	}
	return best + ticket, best + "{run}", from
}

// proposeSubject is the commit subject from main's recent subjects: the
// template's {Area}: form when more than half start with an area and a
// colon, else the summary alone.
func proposeSubject(subjects []string) (string, string) {
	if len(subjects) < proposeAtLeast {
		return workflow.DefaultSubject, "the template's example; too few commits on main to go by"
	}
	n := 0
	for _, s := range subjects {
		if areaRE.MatchString(s) {
			n++
		}
	}
	if n*2 > len(subjects) {
		return workflow.DefaultSubject, fmt.Sprintf("from main's last %d subjects, %d of which start with an area and a colon", len(subjects), n)
	}
	return "{summary} ({ticket})", fmt.Sprintf("without an area: only %d of main's last %d subjects start with one and a colon", n, len(subjects))
}

// askYes prints question and reads one line of standard input: yes for y
// or yes, in any case; anything else, or nothing, is no.
func askYes(w io.Writer, question string) bool {
	fmt.Fprint(w, question)
	in := stdin
	if in == nil {
		in = os.Stdin
	}
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}
