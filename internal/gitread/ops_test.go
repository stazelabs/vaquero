package gitread_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

// Docs lists the Markdown files on main, any case, sorted; at most MaxDocs
// with more set.
func TestDocsListsMarkdown(t *testing.T) {
	r := gittest.Repo(t)
	r.Write("README.md", "# a\n")
	r.Write("docs/a.MD", "a\n")
	r.Write("docs/b.txt", "b\n")
	r.Write("x/y.markdown", "y\n")
	r.Commit("docs")
	_, g := open(t, r)
	got, more, err := g.Docs(t.Context())
	if err != nil || more || !slices.Equal(got, []string{"README.md", "docs/a.MD", "x/y.markdown"}) {
		t.Fatalf("%q %v %v", got, more, err)
	}

	big := gittest.Repo(t)
	for i := range gitread.MaxDocs + 5 {
		big.Write(fmt.Sprintf("d/f%04d.md", i), "x\n")
	}
	big.Commit("many")
	_, g = open(t, big)
	got, more, err = g.Docs(t.Context())
	if err != nil || !more || len(got) != gitread.MaxDocs || got[0] != "d/f0000.md" {
		t.Fatalf("%d %v %v", len(got), more, err)
	}
}

// Past the output cap Docs keeps the whole entries read, and says more.
func TestDocsOutputCap(t *testing.T) {
	r := gittest.Repo(t)
	for i := range 40 {
		r.Write(fmt.Sprintf("docs/file-number-%02d.md", i), "x\n")
	}
	r.Commit("many")
	_, g := open(t, r)
	// Each entry is the 22-byte name and its NUL. The cap falls just
	// before the ninth's NUL, so the cut-off entry reads as a whole .md
	// name, which the .md filter alone would keep.
	entry := len("docs/file-number-00.md") + 1
	defer gitread.SetDocsLimit(9*entry - 1)()
	got, more, err := g.Docs(t.Context())
	if err != nil || !more || len(got) != 8 {
		t.Fatalf("%d %v %v", len(got), more, err)
	}
	if slices.Contains(got, "docs/file-number-08.md") {
		t.Fatal("the entry the cap cut off was listed")
	}
	for _, p := range got {
		if len(p) != len("docs/file-number-00.md") || p[:5] != "docs/" {
			t.Fatalf("partial path %q", p)
		}
	}
}

// ls-tree -r runs only in Docs' exact form.
func TestDocsRefusedForms(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a.md", "a\n", "one")
	rs, _ := open(t, r)
	h := r.Head()
	for _, args := range [][]string{
		{"-r", h},
		{"-r", "--end-of-options", h},
		{"-r", "--name-only", "--end-of-options", h},
		{"-r", "--name-only", "-z", "--end-of-options", h},
		{"-r", "--name-only", "-z", "--full-tree", "--end-of-options", h, "--", "a.md"},
		{"-r", "--name-only", "-z", "--full-tree", "--end-of-options", h, "a.md"},
		{"-r", "--name-only", "-z", "--full-tree", "--end-of-options", "HEAD"},
		{"-r", "--name-only", "-z", "--full-tree", h},
		{"-r", "--name-only", "-z", "--full-tree", "--end-of-options"},
		{"-r", "--name-only", "-z", "--full-tree", "--end-of-options", h, "--format=%(path)"},
	} {
		if _, err := gitread.RunCommand(rs, t.Context(), r.Dir, "ls-tree", args...); !errors.Is(err, gitread.ErrRefused) {
			t.Errorf("ls-tree %q: %v", args, err)
		}
	}
	if _, err := gitread.RunCommand(rs, t.Context(), r.Dir, "ls-tree", "-r", "--name-only", "-z", "--full-tree", "--end-of-options", h); err != nil {
		t.Errorf("the Docs form: %v", err)
	}
}
