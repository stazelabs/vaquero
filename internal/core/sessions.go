package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
)

// Sessions (run Y, rulings Y-R1 to Y-R4): a session is one agent harness at
// work, registered by the vaquero mcp bridge it runs and kept live by its
// touches. Sessions are presence, not tracker records: start, end and lapse
// each write one event, while a touch writes none (like a claim's
// heartbeat), and the table is never exported.

// SessionLapse is how long a session lives without a touch. The sweep
// (every 30 s) ends it after that, so a lapse is recorded up to 30 s
// later: the docs say "about 2 minutes".
const SessionLapse = 2 * time.Minute

// Limits on what a session reports.
const (
	MaxSessionDoing     = 120  // characters of doing
	MaxSessionPath      = 4096 // bytes of a worktree or repo root
	MaxSessionBranch    = 255  // bytes of a branch name
	MaxSessionWaitingOn = 20   // decision ids waited on
	MaxHarnessSession   = 128  // bytes of the harness's own session id
)

// What a session can wait on: the owner's input, a permission prompt, or
// decisions (waiting_on names them). "" is not waiting.
const (
	WaitingInput      = "input"
	WaitingPermission = "permission"
	WaitingDecision   = "decision"
)

// SessionInput is what a session reports when it starts. Its name comes
// from the acting actor (ruling Y-R3). Worktree and RepoRoot are absolute
// paths or empty: RepoRoot is the repo's main work tree (the caller derives
// it from git's common dir), which names the session's project when a
// project's repo_path is the same path.
type SessionInput struct {
	Harness, Model     string
	HarnessPID         int
	Worktree, RepoRoot string
	Branch             string
}

// SharedSession is another live session in a new one's worktree or on its
// branch (ruling Y-R9).
type SharedSession struct {
	ID, Name, Branch, Worktree string
}

// StartedSession is a new session and the live sessions it shares a
// worktree or branch with.
type StartedSession struct {
	Session gen.Session
	Shared  []SharedSession
}

// SessionState is what a touch reports; nil leaves a field as it is.
// WaitingOn lists decision ids; an empty list clears it. HarnessSession is
// the harness's own session id, from a hook matched by ancestry: it is
// recorded only while none is, and never changes after (a hook naming
// another id doesn't match the session; see the hook handler).
// KeepDecision leaves Waiting and WaitingOn as they are while the session
// waits on a decision still open: only a wait sets and clears that mark, so
// a hook's touch passes it. A mark naming no open decision (answered since,
// or a wait on a ticket alone) is stale and takes the hook's state; a
// Waiting other than decision always clears WaitingOn.
//
// Run Z (VAQ-233): Branch is the branch the session is on now ("" when
// detached); a changed one moves changed_at. Active says the session did
// something (a tool call, a busy hook), which sets active_at; a new doing
// line does too (ruling Z-R8). waiting_since moves when Waiting turns
// non-empty or changes kind, and clears when it turns empty.
type SessionState struct {
	Waiting        *string
	WaitingOn      *[]string
	Doing          *string
	HarnessSession *string
	Branch         *string
	Active         bool
	KeepDecision   bool
}

// SessionPayload is a session.started, session.ended or session.lapsed
// event's payload.
type SessionPayload struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	Branch    string `json:"branch,omitempty"`
	Worktree  string `json:"worktree,omitempty"`
}

func sessionPayload(s gen.Session) SessionPayload {
	return SessionPayload{SessionID: s.ID, Name: s.Name, Branch: s.Branch, Worktree: s.Worktree}
}

// sessionPath checks an absolute path or "", returned cleaned.
func sessionPath(f fields, field, p string) string {
	if p == "" {
		return ""
	}
	switch {
	case hasControl(p) || strings.ContainsAny(p, "\t\n\r"):
		f.add(field, controlMsg)
	case len(p) > MaxSessionPath:
		f.add(field, "Use a shorter path.")
	case !filepath.IsAbs(p):
		f.add(field, "Use an absolute path.")
	}
	return filepath.Clean(p)
}

// sessionBranch checks a branch name, trimmed.
func sessionBranch(f fields, b string) string {
	b = strings.TrimSpace(b)
	switch {
	case hasControl(b) || strings.ContainsAny(b, "\t\n\r"):
		f.add("branch", controlMsg)
	case len(b) > MaxSessionBranch:
		f.add("branch", "Use a shorter branch name.")
	}
	return b
}

// sessionLabel checks a one-line value (no control characters), cut to
// max characters.
func sessionLabel(f fields, field, s string, max int) string {
	s = strings.TrimSpace(s)
	if hasControl(s) || strings.ContainsAny(s, "\t\n\r") {
		f.add(field, controlMsg)
	}
	return units.Clip(s, max)
}

// StartSession registers a session acting as by. Its name is by's name, or
// the lowest of name-2, name-3… that no live session holds; its project is
// the non-archived project whose repo_path is in.RepoRoot. It answers the
// other live sessions sharing its worktree or branch, and refuses nothing
// for sharing.
func (c *Core) StartSession(ctx context.Context, by string, in SessionInput) (StartedSession, error) {
	f := fields{}
	harness := sessionLabel(f, "harness", in.Harness, MaxOriginField)
	model := sessionLabel(f, "model", in.Model, MaxOriginField)
	worktree := sessionPath(f, "worktree", in.Worktree)
	root := sessionPath(f, "repo_root", in.RepoRoot)
	branch := sessionBranch(f, in.Branch)
	if in.HarnessPID < 0 {
		f.add("harness_pid", "A process id is a positive number.")
	}
	if err := f.err(); err != nil {
		return StartedSession{}, err
	}
	var out StartedSession
	err := c.tx(ctx, func(q *gen.Queries) error {
		actor, err := q.GetActor(ctx, by)
		if err != nil {
			return notFound(err, "get actor")
		}
		taken, err := q.ListLiveSessionNames(ctx)
		if err != nil {
			return fmt.Errorf("live session names: %w", err)
		}
		projectID := ""
		if root != "" {
			repos, err := q.ListRepoProjects(ctx)
			if err != nil {
				return fmt.Errorf("repo projects: %w", err)
			}
			for _, p := range repos {
				if filepath.Clean(p.RepoPath) == root {
					projectID = p.ID
					break
				}
			}
		}
		stamp := timefmt.Format(c.Now())
		s := gen.Session{
			ID: idgen.New(), Name: freeName(actor.Name, taken), ActorID: by,
			Harness: harness, Model: model, HarnessPid: int64(in.HarnessPID),
			Worktree: worktree, RepoRoot: root, Branch: branch, ProjectID: nullString(projectID),
			StartedAt: stamp, SeenAt: stamp, ChangedAt: stamp, ActiveAt: stamp,
		}
		if err := q.InsertSession(ctx, gen.InsertSessionParams{
			ID: s.ID, Name: s.Name, ActorID: s.ActorID, Harness: s.Harness, Model: s.Model, HarnessPid: s.HarnessPid,
			Worktree: s.Worktree, RepoRoot: s.RepoRoot, Branch: s.Branch, ProjectID: s.ProjectID,
			StartedAt: s.StartedAt, SeenAt: s.SeenAt, ChangedAt: s.ChangedAt, ActiveAt: s.ActiveAt,
		}); err != nil {
			return fmt.Errorf("insert session: %w", err)
		}
		if out.Session, err = q.GetSession(ctx, s.ID); err != nil {
			return fmt.Errorf("reread session: %w", err)
		}
		shared, err := q.ListSharedSessions(ctx, gen.ListSharedSessionsParams{ID: s.ID, HarnessPid: s.HarnessPid, Worktree: worktree, Branch: branch, RepoRoot: root})
		if err != nil {
			return fmt.Errorf("shared sessions: %w", err)
		}
		for _, o := range shared {
			out.Shared = append(out.Shared, SharedSession{ID: o.ID, Name: o.Name, Branch: o.Branch, Worktree: o.Worktree})
		}
		return c.emit(ctx, q, by, EvSessionStarted, projectID, "", sessionPayload(out.Session))
	})
	return out, err
}

// freeName is base, or base-N for the lowest N from 2 that taken lacks.
func freeName(base string, taken []string) string {
	held := map[string]bool{}
	for _, n := range taken {
		held[n] = true
	}
	if !held[base] {
		return base
	}
	for n := 2; ; n++ {
		if name := base + "-" + strconv.Itoa(n); !held[name] {
			return name
		}
	}
}

// liveSession reads session id for by inside q's transaction: by's own or,
// for the owner, anyone's, live and not past its lapse at now. Anything
// else is ErrNotFound, so another actor learns nothing of it.
func (c *Core) liveSession(ctx context.Context, q *gen.Queries, by, id string, now time.Time) (gen.Session, error) {
	s, err := q.GetSession(ctx, id)
	if err != nil {
		return s, notFound(err, "get session")
	}
	if s.ActorID != by {
		owner, err := byOwner(ctx, q, by)
		if err != nil {
			return s, err
		}
		if !owner {
			return s, ErrNotFound
		}
	}
	if !sessionLive(s, now) {
		return s, ErrNotFound
	}
	return s, nil
}

// waitsOnOpen reports whether a session's waiting_on (a JSON list of
// decision ids, "" for none) names a decision still open for the owner,
// as Now reads it. A decision mark left by a wait that ended not done is
// kept for a hook only while it does: once the decisions are answered, or
// for a wait on a ticket alone, the hook's own state shows (VAQ-233).
func waitsOnOpen(ctx context.Context, q *gen.Queries, waitingOn string) (bool, error) {
	var ids []string
	if waitingOn != "" {
		_ = json.Unmarshal([]byte(waitingOn), &ids) // core writes a JSON list
	}
	if len(ids) == 0 {
		return false, nil
	}
	open, err := q.ListNowDecisions(ctx, ids)
	if err != nil {
		return false, fmt.Errorf("session's decisions: %w", err)
	}
	return len(open) > 0, nil
}

// sessionLive reports whether s is neither ended nor past its lapse at now.
func sessionLive(s gen.Session, now time.Time) bool {
	return !s.EndedAt.Valid && s.SeenAt > timefmt.Format(now.Add(-SessionLapse))
}

// TouchSession is a sign of life from a live session: it moves seen_at,
// sets the fields st names, and moves changed_at when one of them changed.
// It writes no event (ruling Y-R4). Only the session's own actor, or the
// owner, touches it; a session ended, or past SessionLapse even if not yet
// swept, is ErrNotFound: it starts again instead.
func (c *Core) TouchSession(ctx context.Context, by, id string, st SessionState) (gen.Session, error) {
	f := fields{}
	var waiting, waitingOn, doing string
	if st.Waiting != nil {
		waiting = *st.Waiting
		switch waiting {
		case "", WaitingInput, WaitingPermission, WaitingDecision:
		default:
			f.add("waiting", "Use input, permission, decision or nothing.")
		}
	}
	if st.WaitingOn != nil {
		ids := *st.WaitingOn
		if len(ids) > MaxSessionWaitingOn {
			f.add("waiting_on", fmt.Sprintf("Wait on at most %d decisions.", MaxSessionWaitingOn))
		}
		upper := make([]string, 0, len(ids))
		for _, d := range ids {
			if !idgen.Valid(d) {
				f.add("waiting_on", "Name decisions by their ids.")
				break
			}
			upper = append(upper, strings.ToUpper(d))
		}
		if len(upper) > 0 {
			b, _ := json.Marshal(upper) // a list of ULIDs always marshals
			waitingOn = string(b)
		}
	}
	if st.Doing != nil {
		doing = norm.NFC.String(strings.TrimSpace(*st.Doing))
		switch {
		case hasControl(doing) || strings.ContainsAny(doing, "\t\n\r"):
			f.add("doing", controlMsg)
		case utf8.RuneCountInString(doing) > MaxSessionDoing:
			f.add("doing", fmt.Sprintf("Say it in %d characters or fewer.", MaxSessionDoing))
		}
	}
	var harnessSession string
	if st.HarnessSession != nil {
		harnessSession = strings.TrimSpace(*st.HarnessSession)
		switch {
		case hasControl(harnessSession) || strings.ContainsAny(harnessSession, "\t\n\r"):
			f.add("harness_session", controlMsg)
		case len(harnessSession) > MaxHarnessSession:
			f.add("harness_session", "Use a shorter session id.")
		}
	}
	var branch string
	if st.Branch != nil {
		branch = sessionBranch(f, *st.Branch)
	}
	if err := f.err(); err != nil {
		return gen.Session{}, err
	}
	var out gen.Session
	err := c.tx(ctx, func(q *gen.Queries) error {
		now := c.Now()
		s, err := c.liveSession(ctx, q, by, id, now)
		if err != nil {
			return err
		}
		next := s
		keep := st.KeepDecision && s.Waiting == WaitingDecision
		if keep {
			if keep, err = waitsOnOpen(ctx, q, s.WaitingOn); err != nil {
				return err
			}
		}
		if st.Waiting != nil && !keep {
			next.Waiting = waiting
		}
		if st.WaitingOn != nil && !keep {
			next.WaitingOn = waitingOn
		}
		if next.Waiting != WaitingDecision {
			// The ids belong to a decision wait alone: a hook that ends a
			// stale one names none of its own.
			next.WaitingOn = ""
		}
		if st.Doing != nil {
			next.Doing = doing
		}
		if s.HarnessSession == "" {
			next.HarnessSession = harnessSession
		}
		if st.Branch != nil {
			next.Branch = branch
		}
		stamp := timefmt.Format(now)
		next.SeenAt = stamp
		if next.Waiting != s.Waiting || next.WaitingOn != s.WaitingOn || next.Doing != s.Doing || next.Branch != s.Branch {
			next.ChangedAt = stamp
		}
		if st.Active || next.Doing != s.Doing {
			next.ActiveAt = stamp
		}
		switch {
		case next.Waiting == "":
			next.WaitingSince = ""
		case next.Waiting != s.Waiting:
			next.WaitingSince = stamp
		}
		if err := q.TouchSession(ctx, gen.TouchSessionParams{
			SeenAt: next.SeenAt, Waiting: next.Waiting, WaitingOn: next.WaitingOn, Doing: next.Doing, ChangedAt: next.ChangedAt,
			HarnessSession: next.HarnessSession, Branch: next.Branch, ActiveAt: next.ActiveAt, WaitingSince: next.WaitingSince,
			ID: s.ID,
		}); err != nil {
			return fmt.Errorf("touch session: %w", err)
		}
		out = next
		return nil
	})
	return out, err
}

// EndSession ends a session: the bridge's stdin closed, or the owner ended
// it. Only the session's own actor, or the owner, ends it (anyone else gets
// ErrNotFound); a session already ended writes nothing and is no error.
func (c *Core) EndSession(ctx context.Context, by, id string) error {
	return c.tx(ctx, func(q *gen.Queries) error {
		s, err := q.GetSession(ctx, id)
		if err != nil {
			return notFound(err, "get session")
		}
		if s.ActorID != by {
			owner, err := byOwner(ctx, q, by)
			if err != nil {
				return err
			}
			if !owner {
				return ErrNotFound
			}
		}
		if s.EndedAt.Valid {
			return nil
		}
		if err := q.EndSession(ctx, gen.EndSessionParams{EndedAt: nullString(timefmt.Format(c.Now())), ID: s.ID}); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		return c.emit(ctx, q, by, EvSessionEnded, s.ProjectID.String, "", sessionPayload(s))
	})
}

// ExpireSessions ends every live session untouched for SessionLapse, one
// session.lapsed event each with the session's actor, and returns how many.
func (c *Core) ExpireSessions(ctx context.Context) (int, error) {
	n := 0
	err := c.tx(ctx, func(q *gen.Queries) error {
		now := c.Now()
		lapsed, err := q.ListLapsedSessions(ctx, timefmt.Format(now.Add(-SessionLapse)))
		if err != nil {
			return fmt.Errorf("lapsed sessions: %w", err)
		}
		stamp := timefmt.Format(now)
		for _, s := range lapsed {
			if err := q.EndSession(ctx, gen.EndSessionParams{EndedAt: nullString(stamp), ID: s.ID}); err != nil {
				return fmt.Errorf("lapse session: %w", err)
			}
			if err := c.emit(ctx, q, s.ActorID, EvSessionLapsed, s.ProjectID.String, "", sessionPayload(s)); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// claimSession is the session a claim by by records from ctx's origin: its
// SessionID when that names a live session of by's, else "" (the origin is
// reported, not trusted).
func (c *Core) claimSession(ctx context.Context, q *gen.Queries, by string) (string, error) {
	id := OriginFrom(ctx).SessionID
	if id == "" {
		return "", nil
	}
	s, err := q.GetSession(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get session: %w", err)
	}
	if s.ActorID != by || !sessionLive(s, c.Now()) {
		return "", nil
	}
	return s.ID, nil
}

// PruneSessions deletes the sessions that ended before before and returns
// how many. Like the MCP log's pruning it writes no event: a session is
// presence, and its start and end were each recorded when they happened.
// A claim that still names one has its session reference cleared.
func (c *Core) PruneSessions(ctx context.Context, before time.Time) (int64, error) {
	var n int64
	err := c.tx(ctx, func(q *gen.Queries) error {
		var err error
		if n, err = q.PruneSessions(ctx, nullString(timefmt.Format(before))); err != nil {
			return fmt.Errorf("prune sessions: %w", err)
		}
		return nil
	})
	return n, err
}
