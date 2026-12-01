package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// goDirs is a fake tree: the directories holding Go files.
var goDirs = []string{"cmd/vaquero", "internal/core", "internal/workflow", "internal/db", "internal/web/templates",
	"internal/web/static", "internal/web/handlers", "internal/help", "internal/e2e", "scripts/formula"}

func plan(files ...string) Plan {
	return planFor(files, func(d string) bool { return slices.Contains(goDirs, d) })
}

func TestPlanFor(t *testing.T) {
	guards := wholeTree
	for _, c := range []struct {
		files            []string
		changed, readers []string
		all, e2e         bool
	}{
		// A Go file is its package's, and wakes the whole-tree guards.
		{[]string{"internal/core/tickets.go"}, []string{"internal/core"}, guards, false, false},
		// Only a test changed: that package alone, no importers.
		{[]string{"internal/core/tickets_test.go"}, nil, append([]string{"internal/core"}, guards...), false, false},
		// An embedded file is its nearest Go directory's.
		{[]string{"internal/workflow/prompts/work.md"}, []string{"internal/workflow"}, nil, false, false},
		{[]string{"internal/db/migrations/0024_x.sql"}, []string{"internal/db"}, nil, false, false},
		// A root file is the root package's; .vaquero is read by two packages.
		{[]string{"Makefile", ".github/workflows/ci.yml"}, []string{"."}, nil, false, false},
		{[]string{".vaquero/workflow.md"}, []string{"."}, []string{"cmd/vaquero", "internal/workflow"}, false, false},
		// A template or the CSS runs the browser tests too.
		{[]string{"internal/web/templates/page.templ"}, []string{"internal/web/templates"}, []string{"internal/help", "internal/web/handlers"}, false, true},
		{[]string{"internal/web/static/css/input.css"}, []string{"internal/web/static"}, []string{"internal/legal", "internal/web/handlers", "internal/web/templates"}, false, true},
		{[]string{"internal/web/static/js/app.js"}, []string{"internal/web/static"}, []string{"internal/legal", "internal/web/handlers", "internal/web/templates"}, false, true},
		// The browser tests themselves: e2e, and no tagged package in go test.
		{[]string{"internal/e2e/editor_test.go"}, nil, guards, false, true},
		{[]string{"go.sum"}, []string{"."}, nil, true, false},
		{[]string{"packaging/homebrew/vaquero.rb.tmpl"}, []string{"."}, []string{"scripts/formula"}, false, false},
		// The formula's golden is read by the root's TestPublishFormula; a
		// vendored script runs the browser tests (VAQ-322).
		{[]string{"scripts/formula/testdata/vaquero.rb.golden"}, []string{"scripts/formula"}, []string{"."}, false, false},
		{[]string{"internal/web/static/vendor/htmx.min.js"}, []string{"internal/web/static"}, []string{"internal/legal", "internal/web/handlers", "internal/web/templates"}, false, true},
	} {
		got := plan(c.files...)
		readers := slices.Clone(c.readers)
		slices.Sort(readers)
		if !slices.Equal(got.Changed, c.changed) || !slices.Equal(got.Readers, readers) || got.All != c.all || got.E2E != c.e2e {
			t.Errorf("%v: got %+v, want changed %v readers %v all %v e2e %v", c.files, got, c.changed, readers, c.all, c.e2e)
		}
	}
}

func TestBase(t *testing.T) {
	for in, want := range map[string]string{
		"m/x": "m/x", "m/x [m/x.test]": "m/x", "m/x_test [m/x.test]": "m/x", "m/x.test": "m/x",
	} {
		if got := base(in); got != want {
			t.Errorf("base(%q) = %q, want %q", in, got, want)
		}
	}
}

// A package is tested when it changed or its test binary reaches a changed
// one, through a test-only import too; m/e, a reader no package lists, is
// left out.
func TestAffected(t *testing.T) {
	list := "m/a\t\n" +
		"m/b\tm/a\n" +
		"m/c\t\n" +
		"m/c [m/c.test]\tm/x\n" +
		"m/c_test [m/c.test]\tm/c [m/c.test] m/web [m/c.test]\n" +
		"m/c.test\tm/c [m/c.test] m/web [m/c.test] m/a\n" +
		"m/d\tm/e\n"
	got := affected(parseList(strings.NewReader(list)), []string{"m/a"}, []string{"m/e"})
	if want := []string{"m/a", "m/b", "m/c"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// A reader is tested on its own; its importers aren't.
	got = affected(parseList(strings.NewReader(list)), nil, []string{"m/a"})
	if want := []string{"m/a"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Every alsoRead and wholeTree package exists, so go test never names a
// missing one.
func TestTablesNameRealPackages(t *testing.T) {
	root := filepath.Join("..", "..")
	pkgs := slices.Clone(wholeTree)
	for prefix, ps := range alsoRead {
		pkgs = append(pkgs, ps...)
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(prefix))); err != nil {
			t.Errorf("alsoRead names %s, which doesn't exist", prefix)
		}
	}
	for _, p := range pkgs {
		if m, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(p), "*.go")); len(m) == 0 {
			t.Errorf("%s holds no Go files", p)
		}
	}
}
