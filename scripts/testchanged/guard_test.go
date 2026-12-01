package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// notTable are reads the table can't or needn't cover, by test package and
// the module-relative path read, each with the reason.
var notTable = map[string]string{
	// go list -deps of cmd/vaquero: a change in what it links is a go.mod
	// change (which tests everything) or a change under cmd/ (its own tests
	// run, but the dependency listing is only compared to third_party.json).
	"internal/legal|cmd/vaquero": "lists the modules cmd/vaquero links; go.mod and go.sum test everything",
}

// TestTableCoversEveryReadOutsideItsPackage is VAQ-324's guard: alsoRead
// and wholeTree are written by hand, so a new test that reads a file
// outside its own package, or walks the module, would be skipped by make
// test-changed until someone remembered the table. It finds every such
// read, a string literal in a _test.go file that goes through ".." to a
// path that exists (or a call to Join that starts with ".."), and fails
// when planFor would not test that package after a change to what it reads.
func TestTableCoversEveryReadOutsideItsPackage(t *testing.T) {
	root := filepath.Join("..", "..")
	hasGo := func(dir string) bool {
		es, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			return false
		}
		return slices.ContainsFunc(es, func(e fs.DirEntry) bool { return strings.HasSuffix(e.Name(), ".go") })
	}
	found := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".claude", "node_modules", "testdata", "vendor", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		pkg := path.Dir(filepath.ToSlash(rel))
		for _, target := range readsOutside(t, p, pkg) {
			found++
			if !tableCovers(t, root, pkg, target, hasGo) {
				t.Errorf("%s reads %q, which the table in main.go misses: add it to alsoRead (or wholeTree for the module root), or to notTable here with the reason", rel, target)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 10 {
		t.Fatalf("found only %d reads outside a package; the finder is broken", found)
	}
}

// tableCovers reports whether a change to target (module-relative, "." for
// the module root) makes planFor test pkg.
func tableCovers(t *testing.T, root, pkg, target string, hasGo func(string) bool) bool {
	t.Helper()
	if _, ok := notTable[pkg+"|"+target]; ok {
		return true
	}
	if target == "." {
		return slices.Contains(wholeTree, pkg)
	}
	if target == pkg || strings.HasPrefix(target, pkg+"/") {
		return true // its own tree
	}
	// A directory read is a change to any file in it.
	file := target
	if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(target))); err == nil && fi.IsDir() {
		file = target + "/x"
	}
	plan := planFor([]string{file}, hasGo)
	if slices.Contains(plan.Readers, pkg) || plan.All {
		return true
	}
	// Code the package imports is tested with its importers.
	for _, c := range plan.Changed {
		if importsOf(t, root, pkg)["github.com/stazelabs/vaquero/"+c] || c == "." && importsOf(t, root, pkg)["github.com/stazelabs/vaquero"] {
			return true
		}
	}
	return false
}

// importsOf is the import paths of the package in dir (module-relative).
func importsOf(t *testing.T, root, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	es, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, filepath.FromSlash(dir), e.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			s, _ := strconv.Unquote(im.Path.Value)
			out[s] = true
		}
	}
	return out
}

// readsOutside lists, module-relative and cleaned, each existing path
// outside pkg that the test file at file names through "..".
func readsOutside(t *testing.T, file, pkg string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..")
	var out []string
	add := func(lit string, joinedUp bool) {
		lit = filepath.ToSlash(lit)
		if lit == "../" || !strings.HasPrefix(lit, "../") && !joinedUp {
			return
		}
		target := path.Join(pkg, lit)
		if strings.HasPrefix(target, "..") {
			return
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(target))); err != nil {
			return // not a real path: a string a test feeds a validator
		}
		if !slices.Contains(out, target) {
			out = append(out, target)
		}
	}
	joined := map[*ast.BasicLit]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Join" {
			return true
		}
		var parts []string
		for _, a := range call.Args {
			bl, ok := a.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				break
			}
			s, _ := strconv.Unquote(bl.Value)
			parts = append(parts, s)
			joined[bl] = true
		}
		if len(parts) > 0 && parts[0] == ".." {
			add(path.Join(parts...), true)
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		if bl, ok := n.(*ast.BasicLit); ok && bl.Kind == token.STRING && !joined[bl] {
			s, _ := strconv.Unquote(bl.Value)
			add(s, false)
		}
		return true
	})
	return out
}

// TestGuardFindsAMissingEntry holds the guard itself: a read the table
// lacks is reported.
func TestGuardFindsAMissingEntry(t *testing.T) {
	hasGo := func(dir string) bool { return dir == "internal/markdown" }
	if tableCovers(t, filepath.Join("..", ".."), "internal/markdown", "docs/new", hasGo) {
		t.Error("an unlisted read counted as covered")
	}
	if !tableCovers(t, filepath.Join("..", ".."), "internal/legal", "package.json", hasGo) {
		t.Error("a listed read counted as missed")
	}
	if tableCovers(t, filepath.Join("..", ".."), "internal/web", ".", hasGo) {
		t.Error("a package outside wholeTree counted as walking the module")
	}
}
