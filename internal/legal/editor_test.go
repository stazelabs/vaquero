package legal_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/legal"
)

const (
	editorDir    = "../../scripts/editor/"
	editorBundle = "../web/static/vendor/editor.min.js"
	// editorLicences holds build.sh's licence files, one per bundled package.
	editorLicences = "vendor/codemirror"
	// maxEditorBundle is AD-R1's cap on the minified editor bundle.
	maxEditorBundle = 600 * 1024
	// npmURL starts every npm package's notice URL (scripts/notices).
	npmURL = "https://www.npmjs.com/package/"
)

// exactVersion is a pinned version: not a range, tag or URL.
var exactVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// Every npm package bundled into the editor (a dependency in
// package-lock.json, not a dev one, with code in the bundle) has a notice at
// its locked version with its licence text, and package.json pins exact
// versions (AD-R1, AD-R3).
func TestEditorBundleListed(t *testing.T) {
	var pkg struct {
		Deps map[string]string `json:"dependencies"`
		Dev  map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal([]byte(fileHead(t, editorDir+"package.json")), &pkg); err != nil {
		t.Fatal(err)
	}
	if len(pkg.Deps) == 0 {
		t.Fatal("scripts/editor/package.json has no dependencies")
	}
	for _, m := range []map[string]string{pkg.Deps, pkg.Dev} {
		for name, v := range m {
			if !exactVersion.MatchString(v) {
				t.Errorf("scripts/editor/package.json: %s is %q: pin an exact version", name, v)
			}
		}
	}

	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
			Dev     bool   `json:"dev"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(fileHead(t, editorDir+"package-lock.json")), &lock); err != nil {
		t.Fatal(err)
	}
	// build.sh writes a licence for each package with code in the bundle
	// (from esbuild's metafile), so those files name what is bundled; the
	// lock file's other packages are installed but tree-shaken out.
	var shipped []string
	err := filepath.WalkDir(editorLicences, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(editorLicences, path)
		name, ok := strings.CutSuffix(filepath.ToSlash(rel), ".txt")
		if !ok {
			t.Errorf("%s: not a licence file", path)
		}
		shipped = append(shipped, name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]legal.Component{}
	for _, c := range legal.ThirdParty() {
		have[c.Name] = c
	}
	for _, name := range shipped {
		p, ok := lock.Packages["node_modules/"+name]
		switch c, listed := have[name]; {
		case !ok || p.Dev:
			t.Errorf("%s is bundled but not a dependency in package-lock.json", name)
		case !listed:
			t.Errorf("no notice for %s (add it to scripts/notices and run make gen)", name)
		case c.Version != p.Version:
			t.Errorf("%s: the notice says %s, package-lock.json says %s", name, c.Version, p.Version)
		case len(c.License) < 100:
			t.Errorf("%s: licence text missing", name)
		}
	}
	for name, v := range pkg.Deps {
		if !slices.Contains(shipped, name) {
			t.Errorf("package.json's %s has no licence in %s (run make editor)", name, editorLicences)
		}
		if lock.Packages["node_modules/"+name].Version != v {
			t.Errorf("package.json %s is %s; package-lock.json disagrees (run make editor)", name, v)
		}
	}
	// Every notice of an npm package is for one still bundled.
	for name, c := range have {
		if strings.HasPrefix(c.URL, npmURL) {
			if !slices.Contains(shipped, name) {
				t.Errorf("%s has a notice but isn't bundled", name)
			}
		}
	}
}

// The vendored editor stays within AD-R1's cap.
func TestEditorBundleSize(t *testing.T) {
	fi, err := os.Stat(editorBundle)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > maxEditorBundle {
		t.Fatalf("editor.min.js is %d bytes, over the %d cap (AD-R1)", fi.Size(), maxEditorBundle)
	}
	if fi.Size() < 10*1024 {
		t.Fatalf("editor.min.js is %d bytes: not a build", fi.Size())
	}
}
