package board

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
)

// NowState is what a live session needs from the owner, if anything
// (VAQ-233, the design's "Session states"), in precedence order.
type NowState string

const (
	// NowDecision: its last wait named a decision still open (ruling
	// Z-R4), read at read time, so an answer clears it at once.
	NowDecision NowState = "decision"
	// NowTerminal: a hook reported a stop for input or a permission prompt.
	NowTerminal NowState = "terminal"
	// NowQuietState: nothing done for NowQuiet.
	NowQuietState NowState = "quiet"
	// NowWorking: anything else, a wait on a ticket's readiness included.
	NowWorking NowState = "working"
)

// NowQuiet is how long a session does nothing before it reads quiet.
const NowQuiet = 30 * time.Minute

// NowSession is one live session as Now and Focus's Working now show it.
type NowSession struct {
	ID, Name, Branch, Doing string
	// RepoRoot is the main checkout the session works in, as it reported
	// ("" outside git): its Branch is a branch of that repository.
	RepoRoot string
	State    NowState
	// StartedAt, WaitingSince (zero when not waiting) and ActiveAt (the
	// start when the session has done nothing since).
	StartedAt, WaitingSince, ActiveAt time.Time
	// Ticket is the ticket it claims, else the waited decision's first.
	Ticket *NowTicket
	// Claims is the key of every ticket it claims, by key.
	Claims []string
	// ProjectKeys: every claimed ticket's project now, once each, by key;
	// else the waited decision's ticket's project; else every non-archived
	// project whose repo_path is the session's repo root, by key.
	ProjectKeys []string
	// DecisionID, DecisionKind ("plan approval", "question"…) and
	// DecisionSubject (the ticket's key, else the question cut to 60
	// characters) are set when State is NowDecision.
	DecisionID, DecisionKind, DecisionSubject string
	// Last is the session's newest event, nil for none.
	Last *NowEvent
	// ChangedAt is the session's last change (a doing line, a wait, its
	// branch); LastWork is its newest work log entry, nil for none.
	ChangedAt time.Time
	LastWork  *NowWork
}

// NowWork is a session's newest work log entry: its first line, cut to
// core.MaxSessionDoing characters, and when it was written.
type NowWork struct {
	Text string
	At   time.Time
}

// DoingLine is what the session says it is doing (V-R11): its newest work
// log entry when that is newer than the session's last change, else its
// doing line.
func (s NowSession) DoingLine() string {
	if s.LastWork != nil && s.LastWork.At.After(s.ChangedAt) {
		return s.LastWork.Text
	}
	return s.Doing
}

// FirstLine is the first non-blank line of a Markdown text, trimmed and cut
// to n characters: a work log entry in one line.
func FirstLine(text string, n int) string {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			return units.Clip(line, n)
		}
	}
	return ""
}

// NowTicket is a session's ticket, in its project now.
type NowTicket struct {
	Key, Title, ProjectKey string
	Number                 int64
}

// NowEvent is a session's newest event.
type NowEvent struct {
	Kind, TicketKey string
	At              time.Time
}

// NowSubjectMax is how much of a question names a decision with no ticket.
const NowSubjectMax = 60

// NowFor is the sessions of ss in the project key, in ss's order.
func NowFor(ss []NowSession, projectKey string) []NowSession {
	var out []NowSession
	for _, s := range ss {
		if slices.Contains(s.ProjectKeys, projectKey) {
			out = append(out, s)
		}
	}
	return out
}

// LoadNow reads the live sessions (not ended, seen within
// core.SessionLapse of now) in Now's order: waiting on a decision, then on
// the terminal, each longest waiting first; then quiet, longest quiet
// first; then working, longest live first. It runs one query with no
// session and six for any number.
func LoadNow(ctx context.Context, q *gen.Queries, now time.Time) ([]NowSession, error) {
	rows, err := q.ListSessions(ctx, gen.ListSessionsParams{LiveAfter: timefmt.Format(now.Add(-core.SessionLapse))})
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]sql.NullString, 0, len(rows))
	plain := make([]string, 0, len(rows))
	var waited []string
	waitOn := map[string][]string{}
	for _, s := range rows {
		ids = append(ids, sql.NullString{String: s.ID, Valid: true})
		plain = append(plain, s.ID)
		if s.Waiting == core.WaitingDecision && s.WaitingOn != "" {
			var on []string
			_ = json.Unmarshal([]byte(s.WaitingOn), &on) // core writes a JSON list of ids
			waitOn[s.ID] = on
			waited = append(waited, on...)
		}
	}
	claims, err := q.ListSessionClaims(ctx, gen.ListSessionClaimsParams{Ids: ids, Now: timefmt.Null(now)})
	if err != nil {
		return nil, fmt.Errorf("session claims: %w", err)
	}
	decs, err := q.ListNowDecisions(ctx, waited)
	if err != nil {
		return nil, fmt.Errorf("now decisions: %w", err)
	}
	repos, err := q.ListRepoProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("repo projects: %w", err)
	}
	lasts, err := q.ListSessionLastEvents(ctx, plain)
	if err != nil {
		return nil, fmt.Errorf("session last events: %w", err)
	}
	works, err := q.ListSessionLastWorkLog(ctx, plain)
	if err != nil {
		return nil, fmt.Errorf("session last work log: %w", err)
	}

	claimOf := map[string]*NowTicket{}
	claimsOf := map[string][]string{}
	claimProjects := map[string][]string{} // each claimed ticket's project, once, by key
	for _, c := range claims {
		claimsOf[c.SessionID.String] = append(claimsOf[c.SessionID.String], c.ProjectKey+"-"+strconv.FormatInt(c.Number, 10))
		if !slices.Contains(claimProjects[c.SessionID.String], c.ProjectKey) {
			claimProjects[c.SessionID.String] = append(claimProjects[c.SessionID.String], c.ProjectKey)
		}
		if _, ok := claimOf[c.SessionID.String]; !ok { // the first by key
			claimOf[c.SessionID.String] = &NowTicket{Key: c.ProjectKey + "-" + strconv.FormatInt(c.Number, 10),
				Title: c.Title, ProjectKey: c.ProjectKey, Number: c.Number}
		}
	}
	open := map[string]gen.ListNowDecisionsRow{}
	for _, d := range decs {
		open[d.ID] = d
	}
	lastOf := map[string]*NowEvent{}
	for _, l := range lasts {
		at, _ := timefmt.Parse(l.At)
		lastOf[l.SessionID] = &NowEvent{Kind: l.Kind, TicketKey: l.TicketKey, At: at}
	}
	workOf := map[string]*NowWork{}
	for _, w := range works {
		at, _ := timefmt.Parse(w.At)
		workOf[w.SessionID] = &NowWork{Text: FirstLine(w.Body, core.MaxSessionDoing), At: at}
	}

	out := make([]NowSession, 0, len(rows))
	for _, s := range rows {
		n := NowSession{ID: s.ID, Name: s.Name, Branch: s.Branch, Doing: s.Doing, RepoRoot: s.RepoRoot, Ticket: claimOf[s.ID], Claims: claimsOf[s.ID], Last: lastOf[s.ID], LastWork: workOf[s.ID]}
		n.StartedAt, _ = timefmt.Parse(s.StartedAt)
		n.ChangedAt, _ = timefmt.Parse(s.ChangedAt)
		n.ActiveAt = n.StartedAt
		if s.ActiveAt != "" {
			n.ActiveAt, _ = timefmt.Parse(s.ActiveAt)
		}
		if s.WaitingSince != "" {
			n.WaitingSince, _ = timefmt.Parse(s.WaitingSince)
		}
		var dec *gen.ListNowDecisionsRow
		for _, id := range waitOn[s.ID] {
			if d, ok := open[id]; ok {
				dec = &d
				break
			}
		}
		switch {
		case dec != nil:
			n.State, n.DecisionID, n.DecisionKind = NowDecision, dec.ID, decisionKind(dec.Kind, dec.Subject)
			if dec.TicketProjectKey != "" {
				key := dec.TicketProjectKey + "-" + strconv.FormatInt(dec.TicketNumber, 10)
				n.DecisionSubject = key
				if n.Ticket == nil {
					n.Ticket = &NowTicket{Key: key, Title: dec.TicketTitle, ProjectKey: dec.TicketProjectKey, Number: dec.TicketNumber}
				}
			} else {
				n.DecisionSubject = units.Clip(dec.Question, NowSubjectMax)
			}
		case s.Waiting == core.WaitingInput || s.Waiting == core.WaitingPermission:
			n.State = NowTerminal
		case now.Sub(n.ActiveAt) >= NowQuiet:
			n.State = NowQuietState
		default:
			n.State = NowWorking
		}
		if n.State != NowDecision && n.State != NowTerminal {
			n.WaitingSince = time.Time{}
		}
		if keys := claimProjects[s.ID]; len(keys) > 0 {
			n.ProjectKeys = keys
		} else if n.Ticket != nil {
			n.ProjectKeys = []string{n.Ticket.ProjectKey}
		} else if s.RepoRoot != "" {
			root := filepath.Clean(s.RepoRoot)
			for _, p := range repos { // by key
				if filepath.Clean(p.RepoPath) == root {
					n.ProjectKeys = append(n.ProjectKeys, p.Key)
				}
			}
		}
		out = append(out, n)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := nowRank(a.State), nowRank(b.State); ra != rb {
			return ra < rb
		}
		var ta, tb time.Time
		switch a.State {
		case NowDecision, NowTerminal:
			ta, tb = a.WaitingSince, b.WaitingSince
		case NowQuietState:
			ta, tb = a.ActiveAt, b.ActiveAt
		default:
			ta, tb = a.StartedAt, b.StartedAt
		}
		if !ta.Equal(tb) {
			return ta.Before(tb)
		}
		return a.Name < b.Name
	})
	return out, nil
}

func nowRank(s NowState) int {
	switch s {
	case NowDecision:
		return 0
	case NowTerminal:
		return 1
	case NowQuietState:
		return 2
	}
	return 3
}

// decisionKind names a decision as "Waiting on you: …" reads it.
func decisionKind(kind, subject string) string {
	if kind == core.DecisionApproval && subject != "" {
		return subject + " approval"
	}
	return kind
}
