package gitread_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

func TestBranches(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a", "1", "one")
	r.Branch("zeta")
	r.Branch("feature/x")
	r.Checkout("main")
	r.Tag("zeta-tag")
	_, g := open(t, r)
	got, err := g.Branches(t.Context(), 50)
	if err != nil || !slices.Equal(got, []string{"feature/x", "main", "zeta"}) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := g.Branches(t.Context(), 2); err != nil || !slices.Equal(got, []string{"feature/x", "main"}) {
		t.Fatalf("capped: %v %v", got, err)
	}
}

// A revision the repo doesn't have is ErrNoRev, apart from a missing file.
func TestShowNoRevision(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a.md", "a", "one")
	_, g := open(t, r)
	if _, err := g.Show(t.Context(), "nobranch", "a.md"); !errors.Is(err, gitread.ErrNoRev) {
		t.Fatalf("%v", err)
	}
	if _, err := g.Show(t.Context(), "main", "b.md"); !errors.Is(err, gitread.ErrNoFile) || errors.Is(err, gitread.ErrNoRev) {
		t.Fatalf("%v", err)
	}
}

// Commit subjects and author names are untrusted one-line text: C0 and C1
// control characters never leave gitread (M5: no terminal escapes).
func TestCommitTextHasNoControlCharacters(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a", "1", "one")
	r.Git("commit", "-q", "--allow-empty", "-m", "Copy \x1b]52;c;aGk=\x07this\ttab (VAQ-1)", "--author=Ev\u009bil\x1b[2J <e@example.com>")
	r.Git("commit", "-q", "--allow-empty", "-m", "Raw \x9b byte (VAQ-1)")
	_, g := open(t, r)
	cs, err := g.Mentions(t.Context(), "VAQ-1", 10)
	if err != nil || len(cs) != 2 {
		t.Fatalf("%+v %v", cs, err)
	}
	if cs[1].Subject != "Copy ]52;c;aGk=thistab (VAQ-1)" || cs[1].Author != "Evil[2J" {
		t.Fatalf("%q %q", cs[1].Subject, cs[1].Author)
	}
	for _, c := range cs {
		for _, s := range []string{c.Subject, c.Author} {
			for _, r := range s {
				if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
					t.Fatalf("control %U in %q", r, s)
				}
			}
		}
	}
}

// Branches reads no more refs than it needs (M2).
func TestBranchesReadsOnlyWhatItNeeds(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a", "1", "one")
	for _, b := range []string{"b1", "b2", "b3", "b4", "b5"} {
		r.Git("branch", b)
	}
	rs, g := open(t, r)
	rec := gittest.Record(rs)
	if got, err := g.Branches(t.Context(), 2); err != nil || !slices.Equal(got, []string{"b1", "b2"}) {
		t.Fatalf("%v %v", got, err)
	}
	if calls := rec.Calls(); len(calls) != 1 || !slices.ContainsFunc(calls[0], func(a string) bool { return strings.HasPrefix(a, "--count=") }) {
		t.Fatalf("%v", calls)
	}
}

// Blobs reads many files' blob ids in one ls-tree, leaving out what isn't
// a file there.
func TestBlobs(t *testing.T) {
	r := gittest.Repo(t)
	r.Write("docs/a.md", "a\n")
	r.Write("docs/b c.md", "b\n")
	r.Write("*.md", "star\n")
	head := r.Commit("docs")
	rs := gitread.New()
	rec := gittest.Record(rs)
	g, err := rs.Open(t.Context(), r.Dir, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	rec.Reset()
	got, err := g.Blobs(t.Context(), head, []string{"docs/a.md", "docs/b c.md", "docs", "nope.md", "docs/a.md", "*.md"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"docs/a.md": r.Git("rev-parse", "main:docs/a.md"), "docs/b c.md": r.Git("rev-parse", "main:docs/b c.md"), "*.md": r.Git("rev-parse", "main:*.md")}
	if !maps.Equal(got, want) {
		t.Fatalf("Blobs %v, want %v", got, want)
	}
	if n := len(rec.Calls()); n != 1 {
		t.Fatalf("%d commands", n)
	}
	if _, err := g.Blobs(t.Context(), "main", []string{"a.md"}); !errors.Is(err, gitread.ErrInvalid) {
		t.Fatalf("a branch name: %v", err)
	}
	if _, err := g.Blobs(t.Context(), head, []string{"../a.md"}); !errors.Is(err, gitread.ErrInvalid) {
		t.Fatalf("a bad path: %v", err)
	}
	if _, err := g.Blobs(t.Context(), strings.Repeat("0", 40), []string{"a.md"}); !errors.Is(err, gitread.ErrNoRev) {
		t.Fatalf("a missing commit: %v", err)
	}
}

// VAQ-165: RemoteBranches is one for-each-ref over the remote's tracking
// refs; CompareTracked is one rev-list.
func TestRemoteBranchesOneCommand(t *testing.T) {
	bare := gittest.Bare(t)
	seed := gittest.Clone(t, bare)
	seed.WriteCommit("a", "1", "one")
	seed.Git("push", "-q", "origin", "main")
	seed.Branch("feature")
	seed.WriteCommit("b", "1", "two")
	seed.Git("push", "-q", "origin", "feature")
	seed.Branch("local-only")
	rs := gitread.New()
	g, err := rs.Open(t.Context(), seed.Dir, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	rec := gittest.Record(rs)
	got, err := g.RemoteBranches(t.Context())
	if err != nil || len(got) != 2 || !got["main"] || !got["feature"] || got["local-only"] || got["HEAD"] {
		t.Fatalf("%v %v", got, err)
	}
	if n := len(rec.Calls()); n != 1 || rec.Count("for-each-ref") != 1 {
		t.Fatalf("%d calls", n)
	}
	seed.Checkout("feature")
	seed.WriteCommit("c", "1", "three")
	rec.Reset()
	ahead, behind, err := g.CompareTracked(t.Context(), "feature")
	if err != nil || ahead != 1 || behind != 0 || len(rec.Calls()) != 1 {
		t.Fatalf("%d %d %v (%d calls)", ahead, behind, err, len(rec.Calls()))
	}
}

// VAQ-349: RecentBranches lists local and the remote's branches by commit
// date, newest first, each name once, without main or HEAD, capped.
func TestRecentBranches(t *testing.T) {
	bare := gittest.Bare(t)
	r := gittest.Clone(t, bare)
	r.WriteCommit("a", "1", "one")
	r.Branch("feature/old")
	r.WriteCommit("b", "1", "old")
	r.Checkout("main")
	r.Branch("shared")
	r.WriteCommit("c", "1", "shared")
	r.Checkout("main")
	r.Git("push", "-q", "origin", "main", "feature/old", "shared")
	// feature/old is only the remote's now; shared is both.
	r.Git("branch", "-q", "-D", "feature/old")
	r.Branch("feature/new")
	r.WriteCommit("d", "1", "new")
	r.Checkout("main")
	_, g := open(t, r)
	if g.Remote != "origin" {
		t.Fatalf("remote %q", g.Remote)
	}
	got, err := g.RecentBranches(t.Context(), 50)
	if err != nil || !slices.Equal(got, []string{"feature/new", "shared", "feature/old"}) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := g.RecentBranches(t.Context(), 1); err != nil || !slices.Equal(got, []string{"feature/new"}) {
		t.Fatalf("capped: %v %v", got, err)
	}

	// A repo with no commit has no branch.
	empty := gittest.Repo(t)
	_, ge := open(t, empty)
	if got, err := ge.RecentBranches(t.Context(), 50); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
}

// VAQ-349: RecentSubjects is main's latest subjects, merges left out,
// control characters stripped; none before main's first commit.
func TestRecentSubjects(t *testing.T) {
	r := gittest.Repo(t)
	_, g := open(t, r)
	if got, err := g.RecentSubjects(t.Context(), 50); err != nil || got != nil {
		t.Fatalf("no commit: %v %v", got, err)
	}
	r.WriteCommit("a", "1", "Board: one")
	r.Branch("side")
	r.WriteCommit("b", "1", "Side: on a branch")
	r.Checkout("main")
	r.WriteCommit("c", "1", "Core: two \x1b[2Jtwice")
	r.Merge("side", "Merge side")
	got, err := g.RecentSubjects(t.Context(), 50)
	if err != nil || !slices.Equal(got, []string{"Core: two [2Jtwice", "Side: on a branch", "Board: one"}) {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := g.RecentSubjects(t.Context(), 1); err != nil || len(got) != 1 {
		t.Fatalf("capped: %v %v", got, err)
	}
}
