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

// A commit the repo no longer has (unreachable and pruned after a
// force-push) is ErrNoRev to IsAncestor, either way round, not a failure
// of the repo.
func TestIsAncestorPrunedCommit(t *testing.T) {
	r := gittest.Repo(t)
	base := r.WriteCommit("a.md", "a\n", "one")
	r.Branch("feat")
	gone := r.WriteCommit("b.md", "b\n", "feat")
	r.Git("reset", "-q", "--hard", base)
	r.Checkout("main")
	r.Git("branch", "-D", "feat")
	r.Git("reflog", "expire", "--expire=now", "--all")
	r.Git("gc", "-q", "--prune=now")
	if _, err := r.Try("cat-file", "-e", gone); err == nil {
		t.Fatal("the commit wasn't pruned; the test proves nothing")
	}
	_, g := open(t, r)
	for _, pair := range [][2]string{{gone, base}, {base, gone}} {
		if _, err := g.IsAncestor(t.Context(), pair[0], pair[1]); !errors.Is(err, gitread.ErrNoRev) {
			t.Errorf("IsAncestor %v: %v", pair, err)
		}
	}
	if in, err := g.IsAncestor(t.Context(), base, base); err != nil || !in {
		t.Fatalf("%v %v", in, err)
	}
}

// BranchHead is a branch's commit (ErrNoRev once it is gone); IsAncestor
// compares two hashes either way and refuses anything else; RefTips lists
// a prefix's refs with their commits, an annotated tag peeled.
func TestBranchHeadIsAncestorRefTips(t *testing.T) {
	r := gittest.Repo(t)
	base := r.WriteCommit("a.md", "a\n", "one")
	r.Branch("feat")
	tip := r.WriteCommit("b.md", "b\n", "feat")
	r.Checkout("main")
	r.Tag("v1")
	r.Git("tag", "-a", "v2", "-m", "annotated", "feat")
	r.Git("branch", "gone")
	_, g := open(t, r)
	ctx := t.Context()

	if h, err := g.BranchHead(ctx, "feat"); err != nil || h != tip {
		t.Fatalf("BranchHead feat = %q %v, want %s", h, err, tip)
	}
	if h, err := g.BranchHead(ctx, "gone"); err != nil || h != base {
		t.Fatalf("BranchHead gone = %q %v", h, err)
	}
	r.Git("branch", "-D", "gone")
	if _, err := g.BranchHead(ctx, "gone"); !errors.Is(err, gitread.ErrNoRev) {
		t.Fatalf("a gone branch: %v", err)
	}
	if _, err := g.BranchHead(ctx, "-x"); !errors.Is(err, gitread.ErrInvalid) {
		t.Fatalf("a bad branch: %v", err)
	}

	if in, err := g.IsAncestor(ctx, base, tip); err != nil || !in {
		t.Fatalf("base in tip: %v %v", in, err)
	}
	if in, err := g.IsAncestor(ctx, tip, base); err != nil || in {
		t.Fatalf("tip in base: %v %v", in, err)
	}
	for _, bad := range [][2]string{{"main", tip}, {base, "HEAD"}, {"--all", tip}, {base, ""}} {
		if _, err := g.IsAncestor(ctx, bad[0], bad[1]); !errors.Is(err, gitread.ErrInvalid) {
			t.Errorf("IsAncestor %q: %v", bad, err)
		}
	}

	heads, err := g.RefTips(ctx, "refs/heads/")
	if err != nil || len(heads) != 2 || heads["main"] != base || heads["feat"] != tip {
		t.Fatalf("heads %v %v", heads, err)
	}
	tags, err := g.RefTips(ctx, "refs/tags/")
	if err != nil || len(tags) != 2 || tags["v1"] != base || tags["v2"] != tip {
		t.Fatalf("tags %v %v (want v2 peeled to %s)", tags, err, tip)
	}
	if _, err := g.RefTips(ctx, "refs/remotes/"); !errors.Is(err, gitread.ErrInvalid) {
		t.Fatalf("another prefix: %v", err)
	}
}
