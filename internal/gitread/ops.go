package gitread

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Repo is one project's repo: its work tree, main branch and remote.
// Remote is resolved by Open: "" means origin when the repo has it, else
// none; a named remote the repo doesn't have is none too, so reads that
// don't need the remote still work (settings check the name against
// Remotes).
type Repo struct {
	Path, Main, Remote string

	repos  *Repos
	gitDir string
	url    string // Remote's fetch URL as Open read it, credentials and all
}

// Commit is one commit as the reads list it.
type Commit struct {
	Hash, Short, Subject, Author string
	At                           time.Time // author date, UTC
}

// File is a file at a revision. Text is empty when TooLarge (Size over
// MaxShow); Blob is its blob id either way.
type File struct {
	Blob     string
	Size     int64
	Text     string
	TooLarge bool
}

// Diffstat is the lines added and removed by a set of commits and the
// files they touched (sorted, distinct; a rename counts as its new path).
type Diffstat struct {
	Added, Removed int
	Files          []string
}

// maxDiffstat bounds the commits one Diffstat reads.
const maxDiffstat = 200

// Open checks path is a git work tree (or a directory in one) and returns
// its Repo. mainBranch must be a valid ref name and remote "" or a valid
// remote name (ErrInvalid otherwise); ErrNoGit without git, ErrOldGit
// with a git older than MinVersion, ErrVersionUnreadable when git version
// can't be read; ErrNotRepo for anything git doesn't
// take as a work tree; ErrPartialClone for a partial clone (or a repo
// whose config names a promisor remote) under a git older than
// NoLazyFetchVersion.
func (r *Repos) Open(ctx context.Context, path, mainBranch, remote string) (*Repo, error) {
	if r.git == "" {
		return nil, ErrNoGit
	}
	if r.versionUnreadable() {
		return nil, ErrVersionUnreadable
	}
	if !r.Available() {
		return nil, ErrOldGit
	}
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\n\r") {
		return nil, fmt.Errorf("%w: the repo path must be absolute", ErrInvalid)
	}
	if !ValidRev(mainBranch) {
		return nil, fmt.Errorf("%w: main branch %q", ErrInvalid, mainBranch)
	}
	if remote != "" && !validRemote(remote) {
		return nil, fmt.Errorf("%w: remote %q", ErrInvalid, remote)
	}
	g := &Repo{Path: filepath.Clean(path), Main: mainBranch, repos: r}
	out, err := g.git(ctx, "rev-parse", "--is-inside-work-tree", "--absolute-git-dir", "--show-toplevel", "--show-prefix")
	if err != nil {
		if errors.Is(err, ErrNoGit) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrNotRepo, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 4 || lines[0] != "true" || lines[2] == "" {
		return nil, ErrNotRepo
	}
	g.gitDir = lines[1]
	g.Path = workTreeRoot(g.Path, lines[2], lines[3])
	if !r.atLeast(NoLazyFetchVersion) {
		partial, err := g.partialClone(ctx)
		if err != nil {
			return nil, err
		}
		if partial {
			return nil, ErrPartialClone
		}
	}
	// One get-url says whether the remote exists (exit 2: no such remote)
	// and what its URL is, so a repo costs two commands to open (VAQ-165).
	name := cmp.Or(remote, "origin")
	if validRemote(name) {
		out, err := g.git(ctx, "remote", "get-url", name)
		switch {
		case err == nil:
			first, _, _ := strings.Cut(string(out), "\n")
			g.Remote, g.url = name, strings.TrimSpace(first)
		case exitCode(err) != 2:
			return nil, err
		}
	}
	return g, nil
}

// partialClone reports whether the repo's config makes it a partial clone
// or names a promisor remote: extensions.partialclone, or any remote's
// promisor (unless false) or partialclonefilter. Exit 1 is no match.
//
// The answer is kept per git directory for as long as the process runs
// (a failed read is not kept): a repo turned into a partial clone meanwhile
// is noticed at the next start.
func (g *Repo) partialClone(ctx context.Context) (bool, error) {
	r := g.repos
	r.mu.Lock()
	known, ok := r.partial[g.gitDir]
	r.mu.Unlock()
	if ok {
		return known, nil
	}
	partial, err := g.readPartialClone(ctx)
	if err != nil {
		return false, err
	}
	r.mu.Lock()
	if r.partial == nil {
		r.partial = map[string]bool{}
	}
	r.partial[g.gitDir] = partial
	r.mu.Unlock()
	return partial, nil
}

func (g *Repo) readPartialClone(ctx context.Context) (bool, error) {
	out, err := g.git(ctx, "config", promisorRead...)
	if err != nil {
		if exitCode(err) == 1 {
			return false, nil
		}
		return false, err
	}
	for entry := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if key == "" {
			continue
		}
		if strings.HasSuffix(strings.ToLower(key), ".promisor") {
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "false", "no", "off", "0":
				continue
			}
		}
		return true, nil
	}
	return false, nil
}

// workTreeRoot is the work tree's root for a path inside it: the path as
// given, less its prefix (rev-parse --show-prefix), so the root keeps the
// spelling the owner typed; else git's toplevel (symlinks resolved).
// Every read is relative to the root.
func workTreeRoot(path, toplevel, prefix string) string {
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return path
	}
	if root, ok := strings.CutSuffix(path, "/"+prefix); ok && root != "" {
		return root
	}
	return toplevel
}

// git runs a read in the repo.
func (g *Repo) git(ctx context.Context, sub string, args ...string) ([]byte, error) {
	return g.repos.call(ctx, g.Path, sub, args, MaxOutput)
}

// mainRef is the main branch's full ref name.
func (g *Repo) mainRef() string { return "refs/heads/" + g.Main }

// Head is main's commit.
func (g *Repo) Head(ctx context.Context) (string, error) {
	c, err := g.commit(ctx, g.mainRef())
	if err != nil {
		return "", fmt.Errorf("main branch %s: %w", g.Main, err)
	}
	return c, nil
}

// commit resolves rev (checked by the caller) to a commit hash.
func (g *Repo) commit(ctx context.Context, rev string) (string, error) {
	out, err := g.git(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		if exitCode(err) == 1 {
			return "", fmt.Errorf("%w: %s", ErrNoRev, rev)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// object is the id and type of path at rev; ErrNoFile when absent.
func (g *Repo) object(ctx context.Context, rev, path string) (id, kind string, err error) {
	if !ValidRev(rev) || !ValidPath(path) {
		return "", "", ErrInvalid
	}
	c, err := g.commit(ctx, rev)
	if err != nil {
		return "", "", err
	}
	out, err := g.git(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", c+":"+path)
	if err != nil {
		if exitCode(err) == 1 {
			return "", "", g.noFile(ctx, c)
		}
		return "", "", err
	}
	id = strings.TrimSpace(string(out))
	out, err = g.git(ctx, "cat-file", "-t", id)
	if err != nil {
		return "", "", err
	}
	return id, strings.TrimSpace(string(out)), nil
}

// noFile is ErrNoFile, or ErrPartialRead when commit's tree isn't in a
// partial clone (so the file may well be there on the remote).
func (g *Repo) noFile(ctx context.Context, commit string) error {
	if g.lacksTrees(ctx, commit) {
		return ErrPartialRead
	}
	return ErrNoFile
}

// lacksTrees reports whether the repo is a partial clone that doesn't have
// commit's root tree. It asks only after a read failed, and the config
// read behind it (partialClone) is made once per repo and kept, so a full
// clone pays one command in all, not one per missing file; an answer it
// can't get is no.
func (g *Repo) lacksTrees(ctx context.Context, commit string) bool {
	if !isHash(commit) {
		return false
	}
	if partial, err := g.partialClone(ctx); err != nil || !partial {
		return false
	}
	_, err := g.git(ctx, "cat-file", "-e", commit+"^{tree}")
	return err != nil
}

// Blob is path's blob id at rev: "" and ErrNoFile when rev has no such
// file (a directory isn't one).
func (g *Repo) Blob(ctx context.Context, rev, path string) (string, error) {
	id, kind, err := g.object(ctx, rev, path)
	if err != nil {
		return "", err
	}
	if kind != "blob" {
		return "", ErrNoFile
	}
	return id, nil
}

// maxBlobs is how many paths one ls-tree reads.
const maxBlobs = 200

// Blobs is the blob id of each of paths at commit (a hash, as Head
// answers) that is a file there, in as few commands as the paths allow
// (one ls-tree per 200): a path that isn't a file at commit (absent, a
// directory, a submodule) is left out.
func (g *Repo) Blobs(ctx context.Context, commit string, paths []string) (map[string]string, error) {
	if !isHash(commit) {
		return nil, ErrInvalid
	}
	want := map[string]bool{}
	var list []string
	for _, p := range paths {
		if !ValidPath(p) {
			return nil, ErrInvalid
		}
		if !want[p] {
			want[p] = true
			list = append(list, p)
		}
	}
	out := map[string]string{}
	for len(list) > 0 {
		n := min(len(list), maxBlobs)
		args := append([]string{"-z", "--full-tree", "--end-of-options", commit, "--"}, list[:n]...)
		list = list[n:]
		raw, err := g.git(ctx, "ls-tree", args...)
		if err != nil {
			if exitCode(err) == 128 {
				if g.lacksTrees(ctx, commit) {
					return nil, ErrPartialRead
				}
				return nil, fmt.Errorf("%w: %s", ErrNoRev, commit)
			}
			return nil, err
		}
		// Records: "mode type id\tpath\0".
		for rec := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
			meta, path, ok := strings.Cut(rec, "\t")
			f := strings.Fields(meta)
			if !ok || len(f) != 3 || f[1] != "blob" || !want[path] || !isHash(f[2]) {
				continue
			}
			out[path] = f[2]
		}
	}
	return out, nil
}

// MaxDocs is how many Markdown files Docs returns.
const MaxDocs = 2000

// docsLimit is the output cap of Docs' ls-tree (a variable for tests).
var docsLimit = MaxOutput

// Docs is the Markdown files (.md and .markdown, any case) on main's head,
// sorted, at most MaxDocs; more says there were others, or that the tree
// listing passed the output cap, in which case the whole entries read are
// kept (V-R17). A path that isn't a ValidPath is left out.
func (g *Repo) Docs(ctx context.Context) (paths []string, more bool, err error) {
	head, err := g.Head(ctx)
	if err != nil {
		return nil, false, err
	}
	raw, err := g.repos.call(ctx, g.Path, "ls-tree", []string{"-r", "--name-only", "-z", "--full-tree", "--end-of-options", head}, docsLimit)
	if err != nil {
		if !errors.Is(err, ErrOutputLimit) {
			if exitCode(err) == 128 && g.lacksTrees(ctx, head) {
				return nil, false, ErrPartialRead
			}
			return nil, false, err
		}
		// Keep whole entries only: drop what follows the last NUL.
		more = true
		if i := bytes.LastIndexByte(raw, 0); i >= 0 {
			raw = raw[:i+1]
		} else {
			raw = nil
		}
	}
	for p := range strings.SplitSeq(string(raw), "\x00") {
		ext := strings.ToLower(pathpkg.Ext(p))
		if (ext != ".md" && ext != ".markdown") || !ValidPath(p) || oneLine(p) != p {
			continue
		}
		paths = append(paths, p)
	}
	slices.Sort(paths)
	if len(paths) > MaxDocs {
		paths, more = paths[:MaxDocs], true
	}
	return paths, more, nil
}

// Show is path at rev. Past MaxShow the text is left out and TooLarge set.
func (g *Repo) Show(ctx context.Context, rev, path string) (File, error) {
	id, err := g.Blob(ctx, rev, path)
	if err != nil {
		return File{}, err
	}
	out, err := g.git(ctx, "cat-file", "-s", id)
	if err != nil {
		return File{}, err
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return File{}, fmt.Errorf("gitread: size of %s: %w", path, err)
	}
	f := File{Blob: id, Size: size}
	if size > MaxShow {
		f.TooLarge = true
		return f, nil
	}
	text, err := g.repos.call(ctx, g.Path, "cat-file", []string{"blob", id}, MaxShow)
	if err != nil {
		if errors.Is(err, ErrOutputLimit) {
			f.TooLarge = true
			return f, nil
		}
		return File{}, err
	}
	f.Text = string(text)
	return f, nil
}

// Follow is where path, as it was at since, is on main now: renames on
// main's first-parent history since then are followed in order. gone is
// true when main has no file there.
func (g *Repo) Follow(ctx context.Context, path, since string) (current string, gone bool, err error) {
	if current, err = g.follow(ctx, path, since, g.mainRef()); err != nil {
		return "", false, err
	}
	if _, err := g.Blob(ctx, g.mainRef(), current); err != nil {
		if errors.Is(err, ErrNoFile) {
			return current, true, nil
		}
		return "", false, err
	}
	return current, false, nil
}

// Rename is one rename on main's first-parent history.
type Rename struct{ From, To string }

// Renames is every rename on head's first-parent history since since, in
// order (head a commit hash on main, as Head answers): one history walk
// for every path pinned at since. FollowRenames applies them to a path.
func (g *Repo) Renames(ctx context.Context, since, head string) ([]Rename, error) {
	if !isHash(head) {
		return nil, ErrInvalid
	}
	return g.renames(ctx, since, head)
}

// FollowRenames is where path is after renames, applied in order.
func FollowRenames(path string, renames []Rename) string {
	for _, r := range renames {
		if r.From == path {
			path = r.To
		}
	}
	return path
}

// follow is path's renames on tip's first-parent history since since.
func (g *Repo) follow(ctx context.Context, path, since, tip string) (string, error) {
	if !ValidPath(path) {
		return "", ErrInvalid
	}
	list, err := g.renames(ctx, since, tip)
	if err != nil {
		return "", err
	}
	return FollowRenames(path, list), nil
}

// renames is the renames on tip's first-parent history since since.
func (g *Repo) renames(ctx context.Context, since, tip string) ([]Rename, error) {
	if !ValidRev(since) {
		return nil, ErrInvalid
	}
	from, err := g.commit(ctx, since)
	if err != nil {
		return nil, err
	}
	out, err := g.git(ctx, "log", "-z", "--reverse", "--first-parent", "--diff-merges=first-parent", "--format=",
		"--name-status", "-M", "--diff-filter=RD", "--no-textconv", "--no-ext-diff", "--no-show-signature",
		"--end-of-options", "^"+from, tip)
	if err != nil {
		return nil, err
	}
	var list []Rename
	f := bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0})
	for i := 0; i < len(f); {
		status := strings.TrimLeft(string(f[i]), "\n")
		switch {
		case status == "":
			i++
		case strings.HasPrefix(status, "R") && i+2 < len(f):
			list = append(list, Rename{From: string(f[i+1]), To: string(f[i+2])})
			i += 3
		case i+1 < len(f):
			i += 2
		default:
			i++
		}
	}
	return list, nil
}

// logFormat is a commit as the reads parse it: hash, short hash, subject,
// author and author time, separated by NUL (and each commit ended by one,
// under -z).
const logFormat = "--format=%H%x00%h%x00%s%x00%an%x00%at"

// commits parses logFormat output.
func commits(out []byte) ([]Commit, error) {
	f := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(f) == 1 && f[0] == "" {
		return nil, nil
	}
	if len(f)%5 != 0 {
		return nil, fmt.Errorf("gitread: unexpected log output")
	}
	var list []Commit
	for i := 0; i < len(f); i += 5 {
		at, err := strconv.ParseInt(f[i+4], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("gitread: commit time %q", f[i+4])
		}
		list = append(list, Commit{Hash: strings.TrimPrefix(f[i], "\n"), Short: f[i+1], Subject: oneLine(f[i+2]), Author: oneLine(f[i+3]), At: time.Unix(at, 0).UTC()})
	}
	return list, nil
}

// oneLine is s without C0 or C1 control characters (tabs and DEL too):
// commit subjects and author names are untrusted, and a terminal would
// act on an escape sequence in them. Invalid UTF-8 becomes U+FFFD.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return -1
		}
		return r
	}, s)
}

// log runs git log with logFormat, at most n commits (1 to 1000).
func (g *Repo) log(ctx context.Context, n int, args ...string) ([]Commit, error) {
	n = min(max(n, 1), 1000)
	base := []string{"-z", logFormat, "--max-count=" + strconv.Itoa(n), "--no-textconv", "--no-ext-diff", "--no-show-signature"}
	out, err := g.git(ctx, "log", append(base, args...)...)
	if err != nil {
		return nil, err
	}
	return commits(out)
}

// PathLog is the commits on main that changed path since since (all of
// main's history when since is ""), newest first, following renames.
func (g *Repo) PathLog(ctx context.Context, path, since string, max int) ([]Commit, error) {
	if !ValidPath(path) || (since != "" && !ValidRev(since)) {
		return nil, ErrInvalid
	}
	revs := []string{g.mainRef()}
	if since != "" {
		from, err := g.commit(ctx, since)
		if err != nil {
			return nil, err
		}
		revs = append(revs, "^"+from)
	}
	args := append([]string{"--follow", "--end-of-options"}, revs...)
	return g.log(ctx, max, append(args, "--", path)...)
}

// Mentions is the commits on main whose message contains "(KEY)", the
// repo's commit format, newest first: (VAQ-12) and not (VAQ-123).
func (g *Repo) Mentions(ctx context.Context, key string, max int) ([]Commit, error) {
	if !validKey(key) {
		return nil, ErrInvalid
	}
	return g.log(ctx, max, "--fixed-strings", "--grep=("+key+")", "--end-of-options", g.mainRef())
}

// BranchCommits is branch's commits not on main (main..branch), newest
// first.
func (g *Repo) BranchCommits(ctx context.Context, branch string, max int) ([]Commit, error) {
	if !ValidRev(branch) {
		return nil, ErrInvalid
	}
	if _, err := g.commit(ctx, branch); err != nil {
		return nil, err
	}
	return g.log(ctx, max, "--end-of-options", "^"+g.mainRef(), branch)
}

// RecentCommits counts, up to max, the commits committed since since on
// branch that main lacks (main..branch), or on main itself when branch is
// main: what "has work there" means for a session on that branch.
func (g *Repo) RecentCommits(ctx context.Context, branch string, since time.Time, max int) (int, error) {
	if !ValidRev(branch) {
		return 0, ErrInvalid
	}
	if _, err := g.commit(ctx, branch); err != nil {
		return 0, err
	}
	args := []string{"--since=" + strconv.FormatInt(since.Unix(), 10), "--end-of-options"}
	if branch == g.Main {
		args = append(args, g.mainRef())
	} else {
		args = append(args, "^"+g.mainRef(), branch)
	}
	cs, err := g.log(ctx, max, args...)
	return len(cs), err
}

// CommitsPastMain counts the commits a local branch has that main hasn't
// (main..branch) in one rev-list, for where a project stopped (VAQ-346);
// ErrNoRev when the repo has no such branch.
func (g *Repo) CommitsPastMain(ctx context.Context, branch string) (int, error) {
	if !ValidRev(branch) {
		return 0, ErrInvalid
	}
	out, err := g.git(ctx, "rev-list", "--count", "--end-of-options", "^"+g.mainRef(), "refs/heads/"+branch)
	if err != nil {
		if exitCode(err) == 128 {
			return 0, fmt.Errorf("%w: %s", ErrNoRev, branch)
		}
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("gitread: unexpected rev-list output")
	}
	return n, nil
}

// Merged reports whether branch is merged into main (its commit is an
// ancestor of main's).
func (g *Repo) Merged(ctx context.Context, branch string) (bool, error) {
	if !ValidRev(branch) {
		return false, ErrInvalid
	}
	c, err := g.commit(ctx, branch)
	if err != nil {
		return false, err
	}
	head, err := g.Head(ctx)
	if err != nil {
		return false, err
	}
	_, err = g.git(ctx, "merge-base", "--is-ancestor", c, head)
	switch {
	case err == nil:
		return true, nil
	case exitCode(err) == 1:
		return false, nil
	}
	return false, err
}

// OnRemoteMain reports whether commit is on the remote's main branch, as of
// the last fetch (the remote-tracking ref refs/remotes/{remote}/{main}).
// known is false when the repo has no remote or no such ref (never fetched).
func (g *Repo) OnRemoteMain(ctx context.Context, commit string) (on, known bool, err error) {
	if !ValidRev(commit) {
		return false, false, ErrInvalid
	}
	if g.Remote == "" {
		return false, false, nil
	}
	ref := "refs/remotes/" + g.Remote + "/" + g.Main
	there, err := g.refExists(ctx, ref)
	if err != nil || !there {
		return false, false, err
	}
	_, err = g.git(ctx, "merge-base", "--is-ancestor", commit, ref)
	switch {
	case err == nil:
		return true, true, nil
	case exitCode(err) == 1:
		return false, true, nil
	}
	return false, false, err
}

// BranchHead is a local branch's commit (refs/heads/{branch}, never a tag
// or another ref of the name); ErrNoRev when the repo has no such branch.
func (g *Repo) BranchHead(ctx context.Context, branch string) (string, error) {
	if !ValidRev(branch) {
		return "", ErrInvalid
	}
	return g.commit(ctx, "refs/heads/"+branch)
}

// IsAncestor reports whether commit is of or one of its ancestors. Both
// must be commit hashes (resolved already), so the answer for a pair never
// changes and callers may keep it. A hash the repo hasn't got (a commit a
// force-push left behind and gc pruned) is ErrNoRev, found by one
// rev-parse of each after merge-base fails, so a caller can tell it from a
// repo it can't read.
func (g *Repo) IsAncestor(ctx context.Context, commit, of string) (bool, error) {
	if !isHash(commit) || !isHash(of) {
		return false, ErrInvalid
	}
	_, err := g.git(ctx, "merge-base", "--is-ancestor", commit, of)
	switch {
	case err == nil:
		return true, nil
	case exitCode(err) == 1:
		return false, nil
	}
	for _, h := range []string{commit, of} {
		if _, cerr := g.commit(ctx, h); errors.Is(cerr, ErrNoRev) {
			return false, cerr
		}
	}
	return false, err
}

// RefTips is every ref under prefix (refs/heads/ or refs/tags/, nothing
// else) by its name less the prefix, with its commit: an annotated tag is
// peeled to what it tags. One for-each-ref. A name ValidRev refuses is left
// out, so every name can be passed back to the other reads.
func (g *Repo) RefTips(ctx context.Context, prefix string) (map[string]string, error) {
	if prefix != "refs/heads/" && prefix != "refs/tags/" {
		return nil, ErrInvalid
	}
	out, err := g.git(ctx, "for-each-ref", "--format=%(objectname) %(*objectname) %(refname)", prefix)
	if err != nil {
		return nil, err
	}
	tips := map[string]string{}
	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || len(f) > 3 {
			continue
		}
		obj, ref := f[0], f[len(f)-1]
		if len(f) == 3 {
			obj = f[1] // the peeled object
		}
		name, ok := strings.CutPrefix(ref, prefix)
		if !ok || !ValidRev(name) || !isHash(obj) {
			continue
		}
		tips[name] = obj
	}
	return tips, nil
}

// TagExists reports whether the repo has the tag locally.
func (g *Repo) TagExists(ctx context.Context, tag string) (bool, error) {
	if !ValidRev(tag) {
		return false, ErrInvalid
	}
	return g.refExists(ctx, "refs/tags/"+tag)
}

// refExists reports whether a full ref name exists.
func (g *Repo) refExists(ctx context.Context, ref string) (bool, error) {
	_, err := g.git(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", ref)
	switch {
	case err == nil:
		return true, nil
	case exitCode(err) == 1:
		return false, nil
	}
	return false, err
}

// Diffstat is the lines added and removed by commits (each against its
// first parent) and the files they touched. At most 200 commits.
func (g *Repo) Diffstat(ctx context.Context, list []string) (Diffstat, error) {
	d := Diffstat{Files: []string{}}
	if len(list) == 0 {
		return d, nil
	}
	if len(list) > maxDiffstat {
		return d, fmt.Errorf("%w: more than %d commits", ErrInvalid, maxDiffstat)
	}
	for _, c := range list {
		if !isHash(c) {
			return d, ErrInvalid
		}
	}
	args := append([]string{"-z", "--numstat", "--format=", "-M", "--diff-merges=first-parent",
		"--no-textconv", "--no-ext-diff", "--no-show-signature", "--end-of-options"}, list...)
	out, err := g.git(ctx, "show", args...)
	if err != nil {
		return d, err
	}
	seen := map[string]bool{}
	for _, f := range parseNumstat(out) {
		d.Added += f.Added
		d.Removed += f.Removed
		if f.Path != "" && !seen[f.Path] {
			seen[f.Path] = true
			d.Files = append(d.Files, f.Path)
		}
	}
	slices.Sort(d.Files)
	return d, nil
}

// FileStat is one file a commit touched: its path at the commit (a
// rename's new path) and the lines added and removed, Binary when git
// counts none.
type FileStat struct {
	Path           string
	Added, Removed int
	Binary         bool
}

// parseNumstat reads `show -z --numstat` output. Records are
// "added\tremoved\tpath\0", or for a rename "added\tremoved\t\0old\0new\0";
// binary files have "-" counts. Paths are untrusted and go through oneLine
// (shown as is: no escape sequence leaves).
func parseNumstat(out []byte) []FileStat {
	var list []FileStat
	f := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	for i := 0; i < len(f); i++ {
		rec := strings.TrimLeft(f[i], "\n")
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		added, aerr := strconv.Atoi(parts[0])
		removed, rerr := strconv.Atoi(parts[1])
		path := parts[2]
		if path == "" && i+2 < len(f) {
			path = f[i+2]
			i += 2
		}
		list = append(list, FileStat{Path: oneLine(path), Added: added, Removed: removed, Binary: aerr != nil || rerr != nil})
	}
	return list
}

// viewLimit is the output cap of the view reads that can be large, FileStats
// and Tags (a variable for tests).
var viewLimit = MaxOutput

// FileStats is the files one commit touched against its first parent
// (everything, for a root commit), in git's order, renames detected. Past
// the output cap the whole records read are kept and cut is set; use
// FileTotals for the real counts.
func (g *Repo) FileStats(ctx context.Context, commit string) (list []FileStat, cut bool, err error) {
	if !isHash(commit) {
		return nil, false, ErrInvalid
	}
	out, err := g.repos.call(ctx, g.Path, "show", []string{"-z", "--numstat", "--format=", "-M", "--diff-merges=first-parent",
		"--no-textconv", "--no-ext-diff", "--no-show-signature", "--end-of-options", commit}, viewLimit)
	if err != nil {
		if !errors.Is(err, ErrOutputLimit) {
			return nil, false, err
		}
		cut = true
	}
	list = parseNumstat(out)
	if cut && len(list) > 0 {
		list = list[:len(list)-1] // the last record may be cut short
	}
	return list, cut, nil
}

// FileTotals is the number of files one commit touched and the lines added
// and removed, from git's own summary, so it is exact however large the
// commit is.
func (g *Repo) FileTotals(ctx context.Context, commit string) (files, added, removed int, err error) {
	if !isHash(commit) {
		return 0, 0, 0, ErrInvalid
	}
	out, err := g.git(ctx, "show", "--shortstat", "--format=", "-M", "--diff-merges=first-parent",
		"--no-textconv", "--no-ext-diff", "--no-show-signature", "--end-of-options", commit)
	if err != nil {
		return 0, 0, 0, err
	}
	// " 3 files changed, 5 insertions(+), 1 deletion(-)"
	for part := range strings.SplitSeq(strings.TrimSpace(string(out)), ",") {
		f := strings.Fields(part)
		if len(f) < 2 {
			continue
		}
		n, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(f[1], "file"):
			files = n
		case strings.HasPrefix(f[1], "insertion"):
			added = n
		case strings.HasPrefix(f[1], "deletion"):
			removed = n
		}
	}
	return files, added, removed, nil
}

// MaxResolve is how many hashes Commits resolves at once.
const MaxResolve = 200

// Commits maps each hash given (7 to 40 hex digits, any case) to the commit
// it names; one that names no commit (unknown, a blob's id, or ambiguous) is
// left out. One `log --no-walk --ignore-missing` (which drops an unknown name,
// a blob and an ambiguous abbreviation without failing). A hash prefixes the
// full hash it maps to.
func (g *Repo) Commits(ctx context.Context, hashes []string) (map[string]Commit, error) {
	if len(hashes) > MaxResolve {
		return nil, fmt.Errorf("%w: more than %d hashes", ErrInvalid, MaxResolve)
	}
	for _, h := range hashes {
		if !isHash(h) || len(h) > 40 {
			return nil, ErrInvalid
		}
	}
	got := map[string]Commit{}
	if len(hashes) == 0 {
		return got, nil
	}
	lower := make([]string, len(hashes))
	for i, h := range hashes {
		lower[i] = strings.ToLower(h)
	}
	list, err := g.log(ctx, len(hashes), append([]string{"--no-walk", "--ignore-missing", "--abbrev=7", "--end-of-options"}, lower...)...)
	if err != nil {
		return nil, err
	}
	for i, h := range hashes {
		for _, c := range list {
			// git drops an ambiguous abbreviation under --ignore-missing, and
			// another commit asked for by its full hash can look like a
			// match for it: an abbreviation names a commit only when it is
			// at least as long as the shortest one git keeps unique.
			if strings.HasPrefix(c.Hash, lower[i]) && (len(lower[i]) == len(c.Hash) || len(lower[i]) >= len(c.Short)) {
				got[h] = c
				break
			}
		}
	}
	return got, nil
}

// Commit is the commit rev names (a hash, branch or tag, checked by
// ValidRev); ErrNoRev when there is none.
func (g *Repo) Commit(ctx context.Context, rev string) (Commit, error) {
	if !ValidRev(rev) {
		return Commit{}, ErrInvalid
	}
	c, err := g.commit(ctx, rev)
	if err != nil {
		return Commit{}, err
	}
	list, err := g.log(ctx, 1, "--no-walk", "--end-of-options", c)
	if err != nil {
		return Commit{}, err
	}
	if len(list) == 0 {
		return Commit{}, fmt.Errorf("%w: %s", ErrNoRev, rev)
	}
	return list[0], nil
}

// Range is the commits reachable from to and not from from, newest first,
// at most max; from "" means everything up to to. Both are revisions
// (ValidRev); ErrNoRev when either names no commit.
func (g *Repo) Range(ctx context.Context, from, to string, max int) ([]Commit, error) {
	if !ValidRev(to) || (from != "" && !ValidRev(from)) {
		return nil, ErrInvalid
	}
	t, err := g.commit(ctx, to)
	if err != nil {
		return nil, err
	}
	args := []string{"--end-of-options"}
	if from != "" {
		f, err := g.commit(ctx, from)
		if err != nil {
			return nil, err
		}
		args = append(args, "^"+f)
	}
	return g.log(ctx, max, append(args, t)...)
}

// maxTags bounds Tags.
const maxTags = 1000

// Tags is the repo's local tags newest first in git's version order
// (v0.2.0, v0.1.10, v0.1.9), at most 1,000, so a repo with more keeps its
// latest releases. Past the output cap the whole names read are kept. A name
// is untrusted text: one with a control character, or that ValidRev refuses,
// is left out (as RefTips does), so every name can be passed back to the
// other reads.
func (g *Repo) Tags(ctx context.Context) ([]string, error) {
	out, err := g.repos.call(ctx, g.Path, "tag", []string{"--list", "--sort=-v:refname"}, viewLimit)
	if err != nil {
		if !errors.Is(err, ErrOutputLimit) {
			return nil, err
		}
		// Keep whole lines only: drop what follows the last newline.
		out = out[:bytes.LastIndexByte(out, '\n')+1]
	}
	var tags []string
	for line := range strings.SplitSeq(string(out), "\n") {
		name := strings.TrimSpace(line)
		if name != "" && oneLine(name) == name && ValidRev(name) {
			tags = append(tags, name)
			if len(tags) == maxTags {
				break
			}
		}
	}
	return tags, nil
}

// FirstTagContaining is the lowest version tag (git's v:refname order,
// so v0.1.10 follows v0.1.9) whose history contains commit; "" when none.
func (g *Repo) FirstTagContaining(ctx context.Context, commit string) (string, error) {
	if !ValidRev(commit) {
		return "", ErrInvalid
	}
	c, err := g.commit(ctx, commit)
	if err != nil {
		return "", err
	}
	out, err := g.git(ctx, "tag", "--list", "--contains", c, "--sort=v:refname")
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(string(out), "\n")
	// Git allows U+009B and the other C1 controls in a tag name, and a tag is
	// untrusted text: it reaches a terminal and a page, so it is cleaned here,
	// as commit subjects are.
	return oneLine(strings.TrimSpace(first)), nil
}

// Compare counts the commits local (a local branch) has that remoteRef (a
// remote-tracking ref such as origin/main; "" for the repo's remote's
// branch of the same name) hasn't, and the reverse, as of the last fetch.
// ok is false when there is no such remote-tracking ref (never pushed or
// never fetched, or no remote).
func (g *Repo) Compare(ctx context.Context, local, remoteRef string) (ahead, behind int, ok bool, err error) {
	if remoteRef == "" {
		if g.Remote == "" {
			return 0, 0, false, nil
		}
		remoteRef = g.Remote + "/" + local
	}
	if !ValidRev(local) || !ValidRev(remoteRef) {
		return 0, 0, false, ErrInvalid
	}
	there, err := g.refExists(ctx, "refs/remotes/"+remoteRef)
	if err != nil || !there {
		return 0, 0, false, err
	}
	return g.countAhead(ctx, local, remoteRef)
}

// CompareTracked is Compare of local with the remote's branch of the same
// name, when RemoteBranches has just said that branch exists: one command,
// not two.
func (g *Repo) CompareTracked(ctx context.Context, local string) (ahead, behind int, err error) {
	if g.Remote == "" || !ValidRev(local) {
		return 0, 0, ErrInvalid
	}
	ahead, behind, _, err = g.countAhead(ctx, local, g.Remote+"/"+local)
	return ahead, behind, err
}

// countAhead is rev-list --left-right between a local branch and an
// existing remote-tracking ref (both checked).
func (g *Repo) countAhead(ctx context.Context, local, remoteRef string) (ahead, behind int, ok bool, err error) {
	out, err := g.git(ctx, "rev-list", "--count", "--left-right", "--end-of-options", "refs/heads/"+local+"...refs/remotes/"+remoteRef)
	if err != nil {
		return 0, 0, false, err
	}
	a, b, found := strings.Cut(strings.TrimSpace(string(out)), "\t")
	if !found {
		return 0, 0, false, fmt.Errorf("gitread: unexpected rev-list output")
	}
	if ahead, err = strconv.Atoi(a); err == nil {
		behind, err = strconv.Atoi(b)
	}
	if err != nil {
		return 0, 0, false, fmt.Errorf("gitread: unexpected rev-list output")
	}
	return ahead, behind, true, nil
}

// remoteTags is where Fetch puts the remote's tags.
func remoteTags(remote string) string { return "refs/vaquero/remote-tags/" + remote + "/" }

// RemoteTag reports whether the remote has tag, as of the last fetch
// Vaquero ran (Fetch puts the remote's tags under
// refs/vaquero/remote-tags/{remote}/). known is false before Vaquero has
// fetched: no ref there and no fetch by this process (a remote with no
// tags at all reads as unknown after a restart, until the next fetch).
func (g *Repo) RemoteTag(ctx context.Context, tag string) (on bool, known bool, err error) {
	if !ValidRev(tag) {
		return false, false, ErrInvalid
	}
	if g.Remote == "" {
		return false, false, nil
	}
	out, err := g.git(ctx, "for-each-ref", "--count=1", "--format=%(refname)", remoteTags(g.Remote))
	if err != nil {
		return false, false, err
	}
	known = len(bytes.TrimSpace(out)) > 0 || g.repos.hasFetched(g.Path, g.Remote)
	if !known {
		return false, false, nil
	}
	on, err = g.refExists(ctx, remoteTags(g.Remote)+tag)
	return on, true, err
}

// Branches is the repo's local branches, sorted by name, at most limit (1 to
// 1000). A branch whose name ValidRev refuses is left out, so every name
// returned can be passed back to the other reads.
func (g *Repo) Branches(ctx context.Context, limit int) ([]string, error) {
	limit = min(max(limit, 1), 1000)
	// Twice the limit, allowing for names ValidRev drops, and never every
	// ref of a repo with thousands of branches.
	out, err := g.git(ctx, "for-each-ref", "--sort=refname", "--count="+strconv.Itoa(2*limit), "--format=%(refname)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.SplitSeq(string(out), "\n") {
		name, ok := strings.CutPrefix(strings.TrimSpace(line), "refs/heads/")
		if !ok || !ValidRev(name) {
			continue
		}
		names = append(names, name)
		if len(names) == limit {
			break
		}
	}
	return names, nil
}

// RecentBranches is the repo's branch names, most recently committed to
// first: its local branches and its remote's (as of the last fetch, the
// remote's name taken off), each name once, without main, HEAD or a name
// ValidRev refuses, at most limit (1 to 200). One for-each-ref; what
// `vaquero connect` proposes a branch pattern from (VAQ-349).
func (g *Repo) RecentBranches(ctx context.Context, limit int) ([]string, error) {
	limit = min(max(limit, 1), 200)
	prefixes := []string{"refs/heads/"}
	if g.Remote != "" {
		prefixes = append(prefixes, "refs/remotes/"+g.Remote+"/")
	}
	// A branch can be both local and the remote's, and main and HEAD are
	// dropped: twice the limit, and two more, covers both.
	args := append([]string{"--sort=-committerdate", "--count=" + strconv.Itoa(2*limit+2), "--format=%(refname)"}, prefixes...)
	out, err := g.git(ctx, "for-each-ref", args...)
	if err != nil {
		return nil, err
	}
	var names []string
	seen := map[string]bool{}
	for line := range strings.SplitSeq(string(out), "\n") {
		ref := strings.TrimSpace(line)
		for _, p := range prefixes {
			name, ok := strings.CutPrefix(ref, p)
			if !ok || name == "HEAD" || name == g.Main || seen[name] || !ValidRev(name) {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
		if len(names) == limit {
			break
		}
	}
	return names, nil
}

// RecentSubjects is the subjects of main's latest commits that aren't
// merges, newest first, at most limit (1 to 1000), control characters
// left out; none when main has no commit. What `vaquero connect` proposes
// a commit subject from (VAQ-349).
func (g *Repo) RecentSubjects(ctx context.Context, limit int) ([]string, error) {
	ok, err := g.refExists(ctx, g.mainRef())
	if err != nil || !ok {
		return nil, err
	}
	cs, err := g.log(ctx, limit, "--no-merges", "--end-of-options", g.mainRef())
	if err != nil {
		return nil, err
	}
	subjects := make([]string, 0, len(cs))
	for _, c := range cs {
		subjects = append(subjects, c.Subject)
	}
	return subjects, nil
}

// RemoteBranches is the branches the repo's remote has, as of the last
// fetch: the names under refs/remotes/{remote}/ (HEAD and names ValidRev
// refuses left out), in one command. Nothing without a remote.
func (g *Repo) RemoteBranches(ctx context.Context) (map[string]bool, error) {
	if g.Remote == "" {
		return map[string]bool{}, nil
	}
	prefix := "refs/remotes/" + g.Remote + "/"
	out, err := g.git(ctx, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for line := range strings.SplitSeq(string(out), "\n") {
		name, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
		if ok && name != "HEAD" && ValidRev(name) {
			names[name] = true
		}
	}
	return names, nil
}

// Remotes is the repo's remotes, sorted.
func (g *Repo) Remotes(ctx context.Context) ([]string, error) {
	out, err := g.git(ctx, "remote")
	if err != nil {
		return nil, err
	}
	var list []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			list = append(list, line)
		}
	}
	slices.Sort(list)
	return list, nil
}

// remoteURL is the remote's fetch URL as git resolves it, credentials and
// all; "" without a remote.
func (g *Repo) remoteURL(ctx context.Context) (string, error) {
	if g.Remote == "" {
		return "", nil
	}
	if g.url != "" {
		return g.url, nil
	}
	out, err := g.git(ctx, "remote", "get-url", g.Remote)
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(first), nil
}

// RemoteURL is the remote's URL as git reports it, with any credentials
// cut out (DisplayURL); "" without a remote.
func (g *Repo) RemoteURL(ctx context.Context) (string, error) {
	u, err := g.remoteURL(ctx)
	return DisplayURL(u), err
}

// maxCommondir bounds the read of a worktree's commondir file, which
// names one path: a longer file is ignored.
const maxCommondir = 4096

// readCommondir is the path a git directory's commondir file names, ""
// when there is none, it can't be read, or it is longer than maxCommondir.
func readCommondir(gitDir string) string {
	f, err := os.Open(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCommondir+1))
	if err != nil || len(b) > maxCommondir {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// RefStamp changes when the repo's tags or its remote's branches may have
// changed (a tag made, a push, a fetch, refs packed), read without running
// git: the modification times and sizes of the refs/tags and
// refs/remotes/{remote} directories (the one holding main), packed-refs and a reftable's
// tables.list, in the common git directory. A ref written in place is
// renamed over its lock file, so its directory's time moves. It is for
// caching answers that depend on those refs while main's head stays put
// (V-R38); "" when the repo wasn't opened.
func (g *Repo) RefStamp() string {
	if g.gitDir == "" {
		return ""
	}
	common := g.gitDir
	if c := readCommondir(g.gitDir); c != "" {
		if !filepath.IsAbs(c) {
			c = filepath.Join(g.gitDir, c)
		}
		common = filepath.Clean(c)
	}
	paths := []string{"packed-refs", "refs/tags", "reftable/tables.list"}
	if g.Remote != "" {
		// The directory that holds the remote's main (main may have a slash).
		paths = append(paths, pathpkg.Dir("refs/remotes/"+g.Remote+"/"+g.Main))
	}
	var b strings.Builder
	for _, rel := range paths {
		b.WriteString(rel)
		if fi, err := os.Stat(filepath.Join(common, filepath.FromSlash(rel))); err == nil {
			b.WriteString(" " + strconv.FormatInt(fi.ModTime().UnixNano(), 10) + " " + strconv.FormatInt(fi.Size(), 10))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// LastFetch is when the repo last fetched (FETCH_HEAD's modification
// time), by Vaquero or anyone; false when it never has.
func (g *Repo) LastFetch() (time.Time, bool) {
	if g.gitDir == "" {
		return time.Time{}, false
	}
	fi, err := os.Stat(filepath.Join(g.gitDir, "FETCH_HEAD"))
	if err != nil {
		return time.Time{}, false
	}
	return fi.ModTime().UTC(), true
}
