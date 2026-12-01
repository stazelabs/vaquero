// Command testchanged is make test-changed (VAQ-318), a task's own quick
// gate: it tests the packages a change touches and the packages that import
// them, and runs the browser tests (make e2e's scripts/e2e.sh) only when a
// template, the CSS, app.js or the browser tests themselves changed. The
// full gate (make ci and make e2e) stays the run's, once before its merge
// approval; this is its quick pass, not a replacement.
//
// It reads the changed paths, relative to the module root and one per line,
// on standard input (the Makefile gives it git's list against main's merge
// base, plus untracked files; only internal/gitread runs git from Go). A
// path belongs to the package of the nearest directory above it holding Go
// files, so an embedded prompt or a migration counts as its package's; a
// changed go.mod or go.sum tests everything. Every package whose test
// binary depends on a changed package (go list -test -deps) is tested too.
// Some packages are tested on their own, without their importers: one whose
// only changes are its _test.go files, those alsoRead names (their tests
// read files outside their own directory) and, on any Go change, wholeTree
// (guards that walk every Go file).
//
// -n prints what it would run and runs nothing.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// alsoRead maps a path prefix to the packages whose tests read files there
// without importing the package that owns them.
var alsoRead = map[string][]string{
	".vaquero/":                {"cmd/vaquero", "internal/workflow"},
	"testdata/upgrade/":        {"internal/db", "cmd/vaquero"},
	"package.json":             {"internal/legal"},
	"package-lock.json":        {"internal/legal"},
	"scripts/editor/":          {"internal/legal"},
	"packaging/":               {"scripts/formula"},
	"scripts/formula/":         {"."},
	"internal/web/static/":     {"internal/legal", "internal/web/templates", "internal/web/handlers"},
	"internal/web/icons/":      {"internal/legal"},
	"internal/web/templates/":  {"internal/help", "internal/web/handlers"},
	"internal/help/articles/":  {"internal/web/handlers", "internal/markdown"},
	"internal/api/":            {"internal/help"},
	"internal/web/handlers/":   {"internal/help"},
	"internal/web/middleware/": {"internal/help"},
}

// wholeTree are the packages whose tests walk every Go file in the module
// (scripts/testchanged's own guard walks every test file).
var wholeTree = []string{"internal/archive", "internal/db", "internal/gitread", "internal/timefmt", "scripts/testchanged"}

// e2eInputs are the paths whose change runs the browser tests.
var e2eInputs = []string{"internal/web/templates/", "internal/web/static/css/", "internal/web/static/js/app.js", "internal/web/static/vendor/", "internal/e2e/"}

// Plan is what a set of changed paths asks for, as module-relative package
// directories ("." for the module root): Changed are the packages whose
// code changed, tested with every package that imports them; Readers are
// tested on their own (a package with only its tests changed, one whose
// tests read a changed file, the whole-tree guards). All is every package;
// E2E runs the browser tests.
type Plan struct {
	Changed []string
	Readers []string
	All     bool
	E2E     bool
}

// planFor maps changed paths to a Plan; hasGo says whether a directory
// holds Go files.
func planFor(files []string, hasGo func(dir string) bool) Plan {
	var p Plan
	code := map[string]bool{}
	readers := map[string]bool{}
	anyGo := false
	for _, f := range files {
		f = strings.TrimPrefix(path.Clean(filepath.ToSlash(strings.TrimSpace(f))), "./")
		if f == "" || f == "." {
			continue
		}
		if f == "go.mod" || f == "go.sum" {
			p.All = true
		}
		if strings.HasSuffix(f, ".go") {
			anyGo = true
		}
		for _, in := range e2eInputs {
			if f == in || strings.HasPrefix(f, in) {
				p.E2E = true
			}
		}
		d := path.Dir(f)
		for d != "." && !hasGo(d) {
			d = path.Dir(d)
		}
		if d != "internal/e2e" && !strings.HasPrefix(d, "internal/e2e/") {
			if strings.HasSuffix(f, "_test.go") {
				readers[d] = true
			} else {
				code[d] = true
			}
		}
		for prefix, pkgs := range alsoRead {
			if f == prefix || strings.HasPrefix(f, prefix) {
				for _, pkg := range pkgs {
					readers[pkg] = true
				}
			}
		}
	}
	if anyGo {
		for _, pkg := range wholeTree {
			readers[pkg] = true
		}
	}
	for d := range code {
		p.Changed = append(p.Changed, d)
	}
	for d := range readers {
		if !code[d] {
			p.Readers = append(p.Readers, d)
		}
	}
	slices.Sort(p.Changed)
	slices.Sort(p.Readers)
	return p
}

// listed is one package from go list -test: its import path and the import
// paths its test binary depends on, test variants named as their package.
type listed struct {
	path string
	deps []string
}

// base is an import path without go list's test-variant decorations:
// "x [x.test]", "x_test" and "x.test" are all x.
func base(p string) string {
	p, _, _ = strings.Cut(p, " ")
	if q, ok := strings.CutSuffix(p, ".test"); ok {
		return q
	}
	if q, ok := strings.CutSuffix(p, "_test"); ok {
		return q
	}
	return p
}

// parseList reads go list -test's "path dep dep …" lines.
func parseList(r io.Reader) []listed {
	byPath := map[string]*listed{}
	var order []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		head, rest, _ := strings.Cut(sc.Text(), "\t")
		p := base(head)
		if p == "" {
			continue
		}
		l := byPath[p]
		if l == nil {
			l = &listed{path: p}
			byPath[p] = l
			order = append(order, p)
		}
		for d := range strings.FieldsSeq(rest) {
			l.deps = append(l.deps, base(d))
		}
	}
	out := make([]listed, 0, len(order))
	for _, p := range order {
		out = append(out, *byPath[p])
	}
	return out
}

// affected is every listed package that is one of changed or readers
// (import paths), or whose test binary depends on one of changed, sorted.
func affected(pkgs []listed, changed, readers []string) []string {
	var out []string
	for _, l := range pkgs {
		if slices.Contains(changed, l.path) || slices.Contains(readers, l.path) ||
			slices.ContainsFunc(l.deps, func(d string) bool { return slices.Contains(changed, d) }) {
			out = append(out, l.path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func main() {
	dry := flag.Bool("n", false, "print what would run, and run nothing")
	flag.Parse()
	os.Exit(run(*dry, os.Stdin, os.Stdout, os.Stderr))
}

func run(dry bool, in io.Reader, stdout, stderr io.Writer) int {
	var files []string
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		if f := strings.TrimSpace(sc.Text()); f != "" {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		fmt.Fprintln(stdout, "test-changed: nothing changed against main")
		return 0
	}
	p := planFor(files, func(dir string) bool {
		m, _ := filepath.Glob(filepath.Join(filepath.FromSlash(dir), "*.go"))
		return len(m) > 0
	})
	var pkgs []string
	if p.All {
		pkgs = []string{"./..."}
	} else if len(p.Changed)+len(p.Readers) > 0 {
		mod, err := goOut("list", "-m")
		if err != nil {
			fmt.Fprintf(stderr, "test-changed: go list -m: %v\n", err)
			return 1
		}
		mod = strings.TrimSpace(mod)
		paths := func(dirs []string) []string {
			var out []string
			for _, d := range dirs {
				if d == "." {
					out = append(out, mod)
				} else {
					out = append(out, mod+"/"+d)
				}
			}
			return out
		}
		list, err := goOut("list", "-test", "-f", "{{.ImportPath}}\t{{join .Deps \" \"}}", "./...")
		if err != nil {
			fmt.Fprintf(stderr, "test-changed: go list: %v\n", err)
			return 1
		}
		pkgs = affected(parseList(strings.NewReader(list)), paths(p.Changed), paths(p.Readers))
	}
	fmt.Fprintf(stdout, "test-changed: %d changed paths; %d packages to test", len(files), len(pkgs))
	if p.E2E {
		fmt.Fprint(stdout, ", and the browser tests")
	}
	fmt.Fprintln(stdout)
	if dry {
		for _, pkg := range pkgs {
			fmt.Fprintln(stdout, pkg)
		}
		if p.E2E {
			fmt.Fprintln(stdout, "e2e")
		}
		return 0
	}
	if len(pkgs) > 0 {
		if code := goRun(stdout, stderr, append([]string{"test"}, pkgs...)...); code != 0 {
			return code
		}
	}
	if p.E2E {
		return runCmd(stdout, stderr, "./scripts/e2e.sh")
	}
	return 0
}

// goOut runs the go command and returns its standard output.
func goOut(args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	return string(out), err
}

// goRun runs the go command with its output passed through, returning its
// exit code.
func goRun(stdout, stderr io.Writer, args ...string) int {
	return runCmd(stdout, stderr, "go", args...)
}

// runCmd runs a program with its output passed through, returning its exit
// code.
func runCmd(stdout, stderr io.Writer, name string, args ...string) int {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		fmt.Fprintf(stderr, "test-changed: %v\n", err)
		return 1
	}
	return 0
}
