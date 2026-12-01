package gitread_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// runsGit is any exec.Command or exec.CommandContext whose program is the
// literal "git", or a lookup of git on PATH.
var runsGit = regexp.MustCompile(`exec\.Command(Context)?\(\s*(ctx\s*,\s*)?"git"|exec\.LookPath\(\s*"git"\s*\)`)

// gitRunners walks the checkout at root and returns the Go files outside
// root's internal/gitread that run git (relative to root, slash-separated),
// and how many inside it do. It skips build output and installed packages,
// .claude (agent worktrees live in .claude/worktrees), and any directory
// below root holding its own .git, file or directory: another worktree or
// repository is another checkout, not this one (VAQ-295).
func gitRunners(root string) (outside []string, inside int, err error) {
	own := filepath.Join(root, "internal", "gitread")
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".claude", "node_modules", "tmp", "bin", "dist":
				return filepath.SkipDir
			}
			if path != root {
				if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !runsGit.Match(b) {
			return nil
		}
		if path == own || strings.HasPrefix(path, own+string(filepath.Separator)) {
			inside++
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		outside = append(outside, filepath.ToSlash(rel))
		return nil
	})
	return outside, inside, err
}

// Only internal/gitread runs git: everything else asks it.
func TestOnlyGitreadRunsGit(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	outside, inside, err := gitRunners(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range outside {
		t.Errorf("%s runs git; only internal/gitread may", rel)
	}
	if inside == 0 {
		t.Fatal("the pattern finds no git command even in gitread")
	}
}

// VAQ-295: an agent worktree under .claude/worktrees, or any directory
// holding its own .git, carries its own copy of internal/gitread; the walk
// skips it rather than reporting that copy, and still finds an offender in
// the checkout itself.
func TestGitRunnersSkipOtherCheckouts(t *testing.T) {
	root := t.TempDir()
	const runs = "package x\n\nimport \"os/exec\"\n\nvar _ = exec.Command(\"git\", \"status\")\n"
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".git/HEAD", "ref: refs/heads/main\n")
	write("internal/gitread/git.go", runs)
	write("internal/web/bad.go", runs)
	// An agent worktree: a .git file pointing back at the main repository.
	write(".claude/worktrees/sweep-1/.git", "gitdir: ../../../.git/worktrees/sweep-1\n")
	write(".claude/worktrees/sweep-1/internal/gitread/git.go", runs)
	write(".claude/worktrees/sweep-1/internal/web/bad.go", runs)
	// A worktree elsewhere in the tree, and a nested repository.
	write("scratch/wt/.git", "gitdir: /elsewhere/.git/worktrees/wt\n")
	write("scratch/wt/internal/gitread/git.go", runs)
	write("vendor/other/.git/HEAD", "ref: refs/heads/main\n")
	write("vendor/other/run.go", runs)

	outside, inside, err := gitRunners(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(outside, []string{"internal/web/bad.go"}) || inside != 1 {
		t.Errorf("outside %v, inside %d; want [internal/web/bad.go], 1", outside, inside)
	}
}
