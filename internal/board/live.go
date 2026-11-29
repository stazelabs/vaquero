package board

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
)

const (
	// LiveLapseWindow is how far back Live shows a lapsed claim.
	LiveLapseWindow = time.Hour
	// LiveWaitShown is how many items Waiting on you lists (X-R8).
	LiveWaitShown = 5
	// LiveWaitText is how much of a question names a waiting decision.
	LiveWaitText = 80
)

// Live is the Live page's state, read from current state alone (VAQ-176):
// counts, who is working, what waits on the owner, and the scope chips.
type Live struct {
	At       time.Time
	Counts   LiveCounts
	Sessions []NowSession   // LoadNow, NowFor for a project
	Loose    []LooseClaim   // X-R3's claims outside a session
	Lapses   []LiveLapse    // lapsed within LiveLapseWindow, newest first
	Waiting  []WaitItem     // at most LiveWaitShown, X-R8's order
	Scope    []ScopeProject // the chips, by name
}

// LiveCounts are X-R7's five counts.
type LiveCounts struct{ Ready, InFlight, Waiting, Today, Week int }

// LooseClaim is a live claim no live session holds (X-R3). Since is its
// newest ticket.claimed event, Last the ticket's newest event, Quiet when
// that is NowQuiet old. Run is the claimed ticket's unmerged run, if any.
type LooseClaim struct {
	Agent, Key, Title, Run string
	Since, Until, Last     time.Time
	Quiet                  bool
}

// LiveLapse is a claim that lapsed within the window.
type LiveLapse struct {
	Agent, Key string
	At         time.Time
}

// WaitItem is one line of Waiting on you: an open question or approval
// (Href its decision, Key "", Text the question cut to 80 characters), or
// an in-review ticket (Href its page, Key its key, Text its title).
type WaitItem struct{ Href, Key, Text string }

// ScopeProject is a scope chip: a non-archived project.
type ScopeProject struct {
	ID, Key, Name string
	Current       bool
}

// WeekStart is the Monday 00:00 UTC on or before t.
func WeekStart(t time.Time) time.Time {
	t = t.UTC()
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// LoadLive reads Live for every non-archived project, or for the one
// projectID names. It reads in a fixed number of queries whatever the
// number of projects, sessions and claims. Archived projects count and
// show nowhere.
func LoadLive(ctx context.Context, q *gen.Queries, files readiness.Files, now time.Time, projectID string) (Live, error) {
	l := Live{At: now}
	nav, err := q.ListNavProjects(ctx)
	if err != nil {
		return l, fmt.Errorf("live scope: %w", err)
	}
	in := map[string]string{} // project id to key, for the scope
	projectKey := ""
	for _, p := range nav {
		in[p.ID] = p.Key
		cur := p.ID == projectID
		if cur {
			projectKey = p.Key
		}
		l.Scope = append(l.Scope, ScopeProject{ID: p.ID, Key: p.Key, Name: p.Name, Current: cur})
	}
	if projectID != "" && projectKey == "" {
		return l, nil // an archived or unknown project shows nothing
	}
	scoped := func(id string) bool {
		_, ok := in[id]
		return ok && (projectID == "" || id == projectID)
	}

	sessions, err := LoadNow(ctx, q, now)
	if err != nil {
		return l, err
	}
	l.Sessions = sessions
	if projectID != "" {
		l.Sessions = NowFor(sessions, projectKey)
	}

	ready, err := CountReady(ctx, q, files)
	if err != nil {
		return l, fmt.Errorf("live ready: %w", err)
	}
	flow, err := q.ListLiveFlow(ctx, gen.ListLiveFlowParams{
		Day:  timefmt.Format(time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)),
		Week: timefmt.Format(WeekStart(now)),
	})
	if err != nil {
		return l, fmt.Errorf("live flow: %w", err)
	}
	for _, f := range flow {
		if scoped(f.ProjectID) {
			l.Counts.Ready += ready[f.ProjectID]
			l.Counts.InFlight += int(f.InFlight)
			l.Counts.Today += int(f.DoneToday)
			l.Counts.Week += int(f.DoneWeek)
		}
	}
	waits, err := q.CountInboxByProject(ctx)
	if err != nil {
		return l, fmt.Errorf("live waiting: %w", err)
	}
	for _, w := range waits {
		if scoped(w.ProjectID) {
			l.Counts.Waiting += int(w.N)
		}
	}

	decs, err := q.ListInboxDecisions(ctx)
	if err != nil {
		return l, fmt.Errorf("live decisions: %w", err)
	}
	for _, d := range decs {
		if scoped(d.ProjectID) && len(l.Waiting) < LiveWaitShown {
			l.Waiting = append(l.Waiting, WaitItem{Href: "/decisions/" + d.ID, Text: units.Clip(d.Question, LiveWaitText)})
		}
	}
	reviews, err := q.ListInboxReview(ctx)
	if err != nil {
		return l, fmt.Errorf("live review: %w", err)
	}
	for _, r := range reviews {
		if scoped(r.ProjectID) && len(l.Waiting) < LiveWaitShown {
			key := r.ProjectKey + "-" + strconv.FormatInt(r.Number, 10)
			l.Waiting = append(l.Waiting, WaitItem{Href: "/t/" + key, Key: key, Text: r.Title})
		}
	}

	loose, err := q.ListLooseClaims(ctx, gen.ListLooseClaimsParams{Now: timefmt.Null(now), LiveAfter: timefmt.Format(now.Add(-core.SessionLapse))})
	if err != nil {
		return l, fmt.Errorf("live loose claims: %w", err)
	}
	var ids []string
	for _, c := range loose {
		if scoped(c.ProjectID) {
			ids = append(ids, c.TicketID)
		}
	}
	runs, err := q.ListTicketRuns(ctx, ids)
	if err != nil {
		return l, fmt.Errorf("live runs: %w", err)
	}
	runOf := map[string]string{}
	for _, r := range runs {
		if r.Merged == 0 {
			runOf[r.TicketID] = r.Name
		}
	}
	for _, c := range loose {
		if !scoped(c.ProjectID) {
			continue
		}
		lc := LooseClaim{Agent: c.AgentName, Key: c.ProjectKey + "-" + strconv.FormatInt(c.Number, 10), Title: c.Title, Run: runOf[c.TicketID]}
		lc.Until, _ = timefmt.Parse(c.ClaimExpiresAt.String)
		lc.Last, _ = timefmt.Parse(c.LastAt)
		if lc.Since, _ = timefmt.Parse(c.ClaimedAt); lc.Since.IsZero() {
			lc.Since = lc.Last
		}
		lc.Quiet = !lc.Last.IsZero() && now.Sub(lc.Last) >= NowQuiet
		l.Loose = append(l.Loose, lc)
	}

	lapses, err := q.ListRecentLapses(ctx, timefmt.Format(now.Add(-LiveLapseWindow)))
	if err != nil {
		return l, fmt.Errorf("live lapses: %w", err)
	}
	for _, p := range lapses {
		if !scoped(p.ProjectID) || p.ClaimedNow != 0 {
			continue
		}
		at, _ := timefmt.Parse(p.At)
		l.Lapses = append(l.Lapses, LiveLapse{Agent: p.AgentName, Key: p.ProjectKey + "-" + strconv.FormatInt(p.Number, 10), At: at})
	}
	sort.SliceStable(l.Lapses, func(i, j int) bool { return l.Lapses[i].At.After(l.Lapses[j].At) })
	// A ticket that lapsed twice in the window is one row, its newest lapse.
	seen := map[string]bool{}
	l.Lapses = slices.DeleteFunc(l.Lapses, func(p LiveLapse) bool {
		dup := seen[p.Key]
		seen[p.Key] = true
		return dup
	})
	return l, nil
}
