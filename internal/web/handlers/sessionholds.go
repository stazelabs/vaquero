package handlers

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
)

// A shared-session warning says what the other session holds (VAQ-285): its
// claims, its doing line and whether it has commits on its branch in the
// last hour, so the owner can answer "continue or stop?" at a glance. A
// session that holds no claims and set no doing line, with no recent
// commits, is "coordinating, no claims".

// recentWork is the window of "commits there in the last hour".
const recentWork = time.Hour

// maxRecentCommits caps the count: "50 commits" is as telling as 500.
const maxRecentCommits = 50

// holdsTimeout bounds all the git reads behind one set of holds. The
// SessionStart hook gives up after 2 s (hookBudget) and every claim in a
// shared place waits on these reads, so they get well under that; past it
// the commit counts are left out and the rest of the warning stands.
var holdsTimeout = 500 * time.Millisecond

// sessionHolds is, for each of ss, the words for what it holds, by session
// id: "holds VAQ-1, VAQ-2; doing "X"; 2 commits there in the last hour", or
// "coordinating, no claims". The commit count is left out when the
// session's project or branch can't be read, or not within holdsTimeout.
func sessionHolds(ctx context.Context, d Deps, ss []gen.Session) map[string]string {
	out := map[string]string{}
	if len(ss) == 0 {
		return out
	}
	ids := make([]sql.NullString, len(ss))
	for i, s := range ss {
		ids[i] = sql.NullString{String: s.ID, Valid: true}
	}
	claims := map[string][]string{}
	if cl, err := d.R.ListSessionClaims(ctx, gen.ListSessionClaimsParams{Ids: ids, Now: sql.NullString{String: timefmt.Format(d.Now()), Valid: true}}); err != nil {
		d.Logger.DebugContext(ctx, "session holds: claims", "err", err)
	} else {
		for _, c := range cl {
			claims[c.SessionID.String] = append(claims[c.SessionID.String], c.ProjectKey+"-"+strconv.FormatInt(c.Number, 10))
		}
	}
	gctx, cancel := context.WithTimeout(ctx, holdsTimeout)
	defer cancel()
	repos := map[string]*gitread.Repo{}
	for _, s := range ss {
		n := recentCommits(ctx, gctx, d, repos, s)
		out[s.ID] = holdWords(claims[s.ID], s.Doing, n)
	}
	return out
}

// recentCommits is how many commits s's branch has from the last hour, or
// -1 when that can't be read or isn't a session's own work (no project, no
// repo, no git, a branch the repo lacks, past gctx's deadline, the main
// branch). repos holds each project's repo,
// opened once (nil: it couldn't be).
func recentCommits(ctx, gctx context.Context, d Deps, repos map[string]*gitread.Repo, s gen.Session) int {
	if !s.ProjectID.Valid || s.Branch == "" || gctx.Err() != nil {
		return -1
	}
	repo, seen := repos[s.ProjectID.String]
	if !seen {
		if p, err := d.R.GetProject(ctx, s.ProjectID.String); err == nil {
			if r, f := openRepo(gctx, d, p); f == nil {
				repo = r
			}
		}
		repos[s.ProjectID.String] = repo
	}
	// On main a count would be anyone's commits there, the owner's merges
	// among them, and git's identity can't tell a session from its owner
	// (and gitread reads no config), so main is left out (VAQ-326).
	if repo == nil || s.Branch == repo.Main {
		return -1
	}
	n, err := repo.RecentCommits(gctx, s.Branch, d.Now().Add(-recentWork), maxRecentCommits)
	if err != nil {
		return -1
	}
	return n
}

// holdWords is the phrase for a session that holds claims, shows doing and
// has n recent commits (-1: unknown).
func holdWords(claims []string, doing string, n int) string {
	doing = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, doing))
	var commits string
	switch {
	case n == 1:
		commits = "1 commit there in the last hour"
	case n > 1:
		commits = strconv.Itoa(n) + " commits there in the last hour"
	}
	if len(claims) == 0 && doing == "" {
		if commits != "" {
			return "no claims, " + commits
		}
		if n == 0 {
			return "coordinating, no claims"
		}
		return "no claims"
	}
	var parts []string
	if len(claims) > 0 {
		parts = append(parts, "holds "+strings.Join(claims, ", "))
	}
	if doing != "" {
		parts = append(parts, "doing \""+units.Clip(doing, 120)+"\"")
	}
	switch {
	case commits != "":
		parts = append(parts, commits)
	case n == 0:
		parts = append(parts, "no commits there in the last hour")
	}
	return strings.Join(parts, "; ")
}

// sessionRows reads the live sessions with these ids, in order, leaving out
// any that has ended meanwhile.
func sessionRows(ctx context.Context, d Deps, ids []string) []gen.Session {
	var out []gen.Session
	for _, id := range ids {
		if s, err := d.R.GetSession(ctx, id); err == nil {
			out = append(out, s)
		}
	}
	return out
}
