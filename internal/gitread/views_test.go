package gitread_test

import (
	"crypto/sha1"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// ambiguousPair makes two unreferenced commits in r whose hashes share their
// first 7 characters, by trying messages until two hash alike (the hash is
// computed here, then the commit made by git with the same fields).
func ambiguousPair(t *testing.T, r *gittest.R) (a, b string) {
	t.Helper()
	const at = "1700000000 +0000"
	who := gittest.AuthorName + " <" + gittest.AuthorEmail + "> " + at
	seen := map[string]int{}
	var ia, ib int
	for i := 0; ; i++ {
		body := fmt.Sprintf("tree %s\nauthor %s\ncommitter %s\n\nm%d\n", emptyTree, who, who, i)
		sum := sha1.Sum([]byte(fmt.Sprintf("commit %d\x00%s", len(body), body)))
		short := fmt.Sprintf("%x", sum[:4])[:7]
		if j, ok := seen[short]; ok {
			ia, ib = j, i
			break
		}
		seen[short] = i
		if i > 2_000_000 {
			t.Fatal("no two commits share a 7-character prefix")
		}
	}
	make := func(i int) string {
		cmd := exec.Command("git", "-C", r.Dir, "commit-tree", "-m", fmt.Sprintf("m%d", i), emptyTree)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME="+gittest.AuthorName, "GIT_AUTHOR_EMAIL="+gittest.AuthorEmail, "GIT_AUTHOR_DATE="+at,
			"GIT_COMMITTER_NAME="+gittest.AuthorName, "GIT_COMMITTER_EMAIL="+gittest.AuthorEmail, "GIT_COMMITTER_DATE="+at)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	a, b = make(ia), make(ib)
	if a[:7] != b[:7] || a == b {
		t.Fatalf("pair %s %s doesn't share a prefix", a, b)
	}
	return a, b
}

func TestCommitsResolve(t *testing.T) {
	r := gittest.Repo(t)
	c1 := r.WriteCommit("a.txt", "a\n", "one (VAQ-1)")
	c2 := r.WriteCommit("b.txt", "b\n", "two")
	blob := r.Git("rev-parse", "HEAD:a.txt")
	_, g := open(t, r)
	ctx := t.Context()

	got, err := g.Commits(ctx, []string{c1, c2[:7], "deadbee", blob[:7], strings.ToUpper(c2[:10])})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %v, want the two commits (the upper-case spelling too)", got)
	}
	if got[c1].Hash != c1 || got[c1].Subject != "one (VAQ-1)" {
		t.Errorf("full hash: %+v", got[c1])
	}
	if got[c2[:7]].Hash != c2 || !strings.HasPrefix(got[c2[:7]].Hash, c2[:7]) {
		t.Errorf("short hash: %+v", got[c2[:7]])
	}
	if _, ok := got["deadbee"]; ok {
		t.Error("an unknown hash resolved")
	}
	if _, ok := got[blob[:7]]; ok {
		t.Error("a blob's id resolved")
	}

	// Refused: not hex, too short, too long, too many.
	for _, bad := range []string{"zzzzzzz", "abc123", strings.Repeat("a", 41), "main"} {
		if _, err := g.Commits(ctx, []string{bad}); !errors.Is(err, gitread.ErrInvalid) {
			t.Errorf("Commits %q: %v", bad, err)
		}
	}
	if _, err := g.Commits(ctx, make([]string, gitread.MaxResolve+1)); !errors.Is(err, gitread.ErrInvalid) {
		t.Errorf("too many: %v", err)
	}
	if got, err := g.Commits(ctx, nil); err != nil || len(got) != 0 {
		t.Errorf("none: %v %v", got, err)
	}
}

func TestCommitsAmbiguousLeftOut(t *testing.T) {
	r := gittest.Repo(t)
	c1 := r.WriteCommit("a.txt", "a\n", "one")
	a, b := ambiguousPair(t, r)
	_, g := open(t, r)

	got, err := g.Commits(t.Context(), []string{c1, a[:7], a, b})
	if err != nil {
		t.Fatalf("an ambiguous abbreviation failed the call: %v", err)
	}
	if got[c1].Hash != c1 || got[a].Hash != a || got[b].Hash != b {
		t.Errorf("the unambiguous ones: %v", got)
	}
	if _, ok := got[a[:7]]; ok {
		t.Error("the ambiguous abbreviation resolved")
	}
}

func TestCommitDetail(t *testing.T) {
	r := gittest.Repo(t)
	base := r.WriteCommit("keep.txt", "k\n", "base")
	_, g := open(t, r)
	c, err := g.Commit(t.Context(), base)
	if err != nil || c.Hash != base || c.Subject != "base" || c.Short == "" || c.Author != gittest.AuthorName {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = g.Commit(t.Context(), "main"); err != nil || c.Hash != base {
		t.Fatalf("by branch: %+v %v", c, err)
	}
	if _, err := g.Commit(t.Context(), "nope"); !errors.Is(err, gitread.ErrNoRev) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := g.Commit(t.Context(), "-x"); !errors.Is(err, gitread.ErrInvalid) {
		t.Errorf("refused: %v", err)
	}
}

func TestFileStats(t *testing.T) {
	r := gittest.Repo(t)
	r.Write("edit.txt", "1\n2\n3\n")
	r.Write("gone.txt", "bye\n")
	r.Write("move.txt", "a long enough body\nto be seen as a rename\nby git\n")
	r.Commit("base")
	r.Write("edit.txt", "1\n2\n3\n4\n5\n")
	r.Remove("gone.txt")
	r.Rename("move.txt", "moved.txt")
	r.Write("new.txt", "n\n")
	r.Write("bin.dat", "a\x00b\x00c\n")
	c := r.Commit("change")
	_, g := open(t, r)

	got, _, err := g.FileStats(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]gitread.FileStat{}
	for _, f := range got {
		by[f.Path] = f
	}
	if f := by["edit.txt"]; f.Added != 2 || f.Removed != 0 || f.Binary {
		t.Errorf("edit: %+v", f)
	}
	if f := by["gone.txt"]; f.Added != 0 || f.Removed != 1 {
		t.Errorf("delete: %+v", f)
	}
	if f, ok := by["moved.txt"]; !ok || f.Added != 0 || f.Removed != 0 {
		t.Errorf("rename (new path, no change): %+v in %v", f, got)
	}
	if _, ok := by["move.txt"]; ok {
		t.Errorf("a rename listed its old path: %v", got)
	}
	if f := by["new.txt"]; f.Added != 1 {
		t.Errorf("add: %+v", f)
	}
	if f := by["bin.dat"]; !f.Binary {
		t.Errorf("binary: %+v", f)
	}
	// The root commit lists its files.
	first, _, err := g.FileStats(t.Context(), r.Rev("HEAD~1"))
	if err != nil || len(first) != 3 {
		t.Errorf("root: %v %v", first, err)
	}
	if _, _, err := g.FileStats(t.Context(), "main"); !errors.Is(err, gitread.ErrInvalid) {
		t.Errorf("a name isn't a hash: %v", err)
	}
}

func TestRangeAndTags(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a", "1\n", "one")
	r.Tag("v0.1.9")
	r.WriteCommit("a", "2\n", "two")
	r.WriteCommit("a", "3\n", "three")
	r.Tag("v0.1.10")
	r.WriteCommit("a", "4\n", "four")
	r.Tag("v0.2.0")
	_, g := open(t, r)
	ctx := t.Context()

	tags, err := g.Tags(ctx)
	if err != nil || !slices.Equal(tags, []string{"v0.2.0", "v0.1.10", "v0.1.9"}) {
		t.Fatalf("tags %v %v", tags, err)
	}
	subjects := func(cs []gitread.Commit) []string {
		var s []string
		for _, c := range cs {
			s = append(s, c.Subject)
		}
		return s
	}
	between, err := g.Range(ctx, "v0.1.9", "v0.1.10", 10)
	if err != nil || !slices.Equal(subjects(between), []string{"three", "two"}) {
		t.Fatalf("between %v %v", subjects(between), err)
	}
	first, err := g.Range(ctx, "", "v0.1.9", 10)
	if err != nil || !slices.Equal(subjects(first), []string{"one"}) {
		t.Fatalf("first %v %v", subjects(first), err)
	}
	if cs, err := g.Range(ctx, "v0.1.10", "v0.2.0", 1); err != nil || len(cs) != 1 {
		t.Fatalf("max: %v %v", cs, err)
	}
	if _, err := g.Range(ctx, "v0.1.9", "v9", 10); !errors.Is(err, gitread.ErrNoRev) {
		t.Errorf("unknown tag: %v", err)
	}
	for _, bad := range [][2]string{{"-x", "main"}, {"", "a..b"}, {"", ""}} {
		if _, err := g.Range(ctx, bad[0], bad[1], 10); !errors.Is(err, gitread.ErrInvalid) {
			t.Errorf("Range %q: %v", bad, err)
		}
	}
}

// A tag's name is untrusted text: one a control character would change is
// left out, not listed cleaned.
func TestTagsHostileName(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a", "1\n", "one")
	r.Tag("v1")
	r.Tag("v2\u009b")
	_, g := open(t, r)
	tags, err := g.Tags(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tags, []string{"v1"}) {
		t.Errorf("tags %q, want only v1", tags)
	}
}

// Past the output cap Tags keeps the newest whole names, not the oldest.
func TestTagsNewestSurviveTheCap(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a", "1\n", "one")
	for i := range 40 {
		r.Tag(fmt.Sprintf("v0.%d.0", i))
	}
	_, g := open(t, r)
	defer gitread.SetViewLimit(100)()
	tags, err := g.Tags(t.Context())
	if err != nil {
		t.Fatalf("a cut list failed: %v", err)
	}
	if len(tags) < 5 || len(tags) >= 40 || tags[0] != "v0.39.0" {
		t.Fatalf("tags %q", tags)
	}
	for _, tag := range tags {
		if !strings.HasPrefix(tag, "v0.") || !strings.HasSuffix(tag, ".0") {
			t.Errorf("a cut name: %q", tag)
		}
	}
}

// A commit past the output cap lists the files read, marked cut, and
// FileTotals still counts them all.
func TestFileStatsCutAndTotals(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("seed", "s\n", "seed")
	for i := range 40 {
		r.Write(fmt.Sprintf("dir/file-%02d.txt", i), "x\ny\n")
	}
	c := r.Commit("many")
	_, g := open(t, r)
	ctx := t.Context()

	files, added, removed, err := g.FileTotals(ctx, c)
	if err != nil || files != 40 || added != 80 || removed != 0 {
		t.Fatalf("totals %d %d %d %v", files, added, removed, err)
	}
	if list, cut, err := g.FileStats(ctx, c); err != nil || cut || len(list) != 40 {
		t.Fatalf("uncut: %d %v %v", len(list), cut, err)
	}
	defer gitread.SetViewLimit(200)()
	list, cut, err := g.FileStats(ctx, c)
	if err != nil || !cut || len(list) == 0 || len(list) >= 40 {
		t.Fatalf("cut: %d %v %v", len(list), cut, err)
	}
	for _, f := range list {
		if !strings.HasPrefix(f.Path, "dir/file-") || !strings.HasSuffix(f.Path, ".txt") || f.Added != 2 {
			t.Errorf("a cut record: %+v", f)
		}
	}
	if _, _, _, err := g.FileTotals(ctx, "main"); !errors.Is(err, gitread.ErrInvalid) {
		t.Errorf("a name isn't a hash: %v", err)
	}
}

// log, show and tag run only in the forms the views use.
func TestViewsRefusedForms(t *testing.T) {
	r := gittest.Repo(t)
	h := r.WriteCommit("a.md", "a\n", "one")
	rs, _ := open(t, r)
	ctx := t.Context()
	refused := []struct {
		sub  string
		args []string
	}{
		{"tag", []string{"--sort=v:refname"}},
		{"tag", []string{"-d", "v1"}},
		{"tag", []string{"v9", h}},
		{"log", []string{"--no-walk", "--ignore-missing", h}},
		{"log", []string{"--no-ext-diff", "--no-textconv", "--no-walk", "--ignore-missing", "--end-of-options", "HEAD~1"}},
		{"log", []string{"--no-ext-diff", "--no-textconv", "--no-walk", "--end-of-options", "--output=x"}},
		{"show", []string{"-z", "--numstat", "--end-of-options", h}},
		{"show", []string{"-z", "--numstat", "--no-ext-diff", "--no-textconv", "--end-of-options", h, "--", "../x"}},
	}
	for _, c := range refused {
		if _, err := gitread.RunCommand(rs, ctx, r.Dir, c.sub, c.args...); !errors.Is(err, gitread.ErrRefused) {
			t.Errorf("%s %q: %v", c.sub, c.args, err)
		}
	}
	for _, c := range []struct {
		sub  string
		args []string
	}{
		{"tag", []string{"--list", "--sort=v:refname"}},
		{"log", []string{"-z", "--no-ext-diff", "--no-textconv", "--no-walk", "--ignore-missing", "--end-of-options", h}},
		{"show", []string{"-z", "--numstat", "--format=", "-M", "--diff-merges=first-parent", "--no-textconv", "--no-ext-diff", "--no-show-signature", "--end-of-options", h}},
	} {
		if _, err := gitread.RunCommand(rs, ctx, r.Dir, c.sub, c.args...); err != nil {
			t.Errorf("%s %q: %v", c.sub, c.args, err)
		}
	}
}
