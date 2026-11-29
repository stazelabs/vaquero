package board

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// How many cards each Focus lane shows before "N more".
const (
	FocusNext     = 5
	FocusFlight   = 8
	FocusFinished = 8
)

// Focus is a project's landing view: what's next, what's in flight and
// what just finished. Each lane shows its first cards; the rest are kept
// (NextRest, Rest, FinishedRest) for the page to open in place, and
// counted (NextMore, More, FinishedMore).
type Focus struct {
	Project gen.Project
	Filter  Filter
	// Next is the ready tickets, by priority (Urgent first, no priority
	// last), then board position; with Mine, the owner's todo tickets come
	// first, in the same order.
	Next, NextRest []Card
	NextMore       int
	// Waiting is the todo tickets that aren't ready, each with why.
	Waiting []Waiting
	// InFlight is a group per in progress status, then per in review
	// status, in board order. Once runs exist, a group per run.
	InFlight []FlightGroup
	// Finished is the tickets done within DoneWindow, newest first, each
	// with its day in When.
	Finished, FinishedRest []Card
	FinishedMore           int
	// NeedsDecision says the project has a "Needs decision" status, which
	// the empty Next lane points to.
	NeedsDecision bool
	// Tags is every tag on the project's tickets, as Board.Tags.
	Tags []string
	// NoTickets says the project has no tickets at all (no filter hides
	// any), which Focus answers with the next steps.
	NoTickets bool
	// At is the instant the view was read at, for the sessions' ages.
	At time.Time
	// Sessions is the live sessions in the project, in Now's order
	// (VAQ-233), set by WithSessions. With any, the In flight lane is
	// Working now: the sessions, then Review (every in-review ticket),
	// then Unclaimed (the in-progress tickets no live session claims).
	Sessions          []NowSession
	Review, Unclaimed []Card
	// byStatus is the in-flight status groups with the run tickets still
	// in them, for WithSessions.
	byStatus []FlightGroup
}

// WithSessions puts the project's live sessions of ss into the view, and
// with any, the Working now lane's in-review and unclaimed in-progress
// tickets, in board order.
func (fo *Focus) WithSessions(ss []NowSession) {
	fo.Sessions = NowFor(ss, fo.Project.Key)
	fo.Review, fo.Unclaimed = nil, nil
	if len(fo.Sessions) == 0 {
		return
	}
	claimed := map[string]bool{}
	for _, s := range fo.Sessions {
		for _, k := range s.Claims {
			claimed[k] = true
		}
	}
	for _, g := range fo.byStatus {
		for _, k := range append(slices.Clip(g.Cards), g.Rest...) {
			switch {
			case g.Status.Category == "in_review":
				fo.Review = append(fo.Review, k)
			case !claimed[k.Key]:
				fo.Unclaimed = append(fo.Unclaimed, k)
			}
		}
	}
}

// Waiting is a todo ticket that isn't ready, and why: "Blocked by KEY",
// "Its epic is blocked by KEY" (the nearest blocked ancestor's blockers,
// S-R3), "Has open sub-tickets", "Claimed by NAME", "Assigned to NAME", then with
// the workflow on its readiness reasons.
type Waiting struct {
	Card
	Reason string
}

// FlightGroup is in-flight work under one header: an unmerged run's
// tickets (Run and its Maker, W-R21), ahead of the status groups, or one
// status's (Run empty).
type FlightGroup struct {
	Run    string
	Maker  string
	Status gen.Status
	Cards  []Card
	Rest   []Card
	More   int
}

// NeedsDecisionStatus is the triage status the empty Next lane names.
const NeedsDecisionStatus = "Needs decision"

// LoadFocus builds the Focus view as of now, narrowed by f as the board
// is (f.Category and f.Status are ignored and dropped). With f.Mine, Next is the
// owner's todo tickets, then the ready ones (ruling M-R2): the ready ones
// are unassigned, so they are read without Mine, and nothing waits.
func LoadFocus(ctx context.Context, q *gen.Queries, files readiness.Files, p gen.Project, owner gen.Actor, f Filter, now time.Time) (Focus, error) {
	f.Category, f.Status = "", ""
	cols, tags, err := columns(ctx, q, files, p, owner, f, time.Time{})
	if err != nil {
		return Focus{}, err
	}
	fo := Focus{Project: p, Filter: f, Tags: tags, NoTickets: !f.Active(), At: now}
	for _, c := range cols {
		if len(c.Cards) > 0 {
			fo.NoTickets = false
		}
	}
	var next, mine, waiting, finished []Card
	if f.Mine {
		all := f
		all.Mine = false
		allCols, _, err := columns(ctx, q, files, p, owner, all, time.Time{})
		if err != nil {
			return Focus{}, err
		}
		for _, c := range allCols {
			if c.Status.Category == "todo" {
				for _, k := range c.Cards {
					if k.Ready {
						next = append(next, k)
					}
				}
			}
		}
	}
	cutoff := now.Add(-DoneWindow)
	runCards, runMaker := map[string][]Card{}, map[string]string{}
	var runOrder []string
	for _, c := range cols {
		if strings.EqualFold(c.Status.Name, NeedsDecisionStatus) {
			fo.NeedsDecision = true
		}
		switch c.Status.Category {
		case "todo":
			for _, k := range c.Cards {
				if f.Mine {
					mine = append(mine, k) // the Mine filter read only the owner's
					continue
				}
				if k.Ready {
					next = append(next, k)
				} else {
					waiting = append(waiting, k)
				}
			}
		case "in_progress", "in_review":
			whole := FlightGroup{Status: c.Status}
			whole.Cards, whole.Rest, whole.More = split(c.Cards, FocusFlight)
			fo.byStatus = append(fo.byStatus, whole)
			var plain []Card
			for _, k := range c.Cards {
				if k.Run == "" {
					plain = append(plain, k)
					continue
				}
				runCards[k.Run] = append(runCards[k.Run], k)
				if _, ok := runMaker[k.Run]; !ok {
					runMaker[k.Run] = k.RunMaker
					runOrder = append(runOrder, k.Run)
				}
			}
			g := FlightGroup{Status: c.Status}
			g.Cards, g.Rest, g.More = split(plain, FocusFlight)
			fo.InFlight = append(fo.InFlight, g)
		case "done":
			for _, k := range c.Cards {
				at, err := timefmt.Parse(k.StatusChangedAt)
				if err != nil || at.Before(cutoff) {
					continue
				}
				k.When = timefmt.DayLabel(at, now)
				finished = append(finished, k)
			}
		}
	}
	// In progress groups before in review ones, each in board order.
	slices.SortStableFunc(fo.InFlight, func(a, b FlightGroup) int {
		return flightRank(a.Status.Category) - flightRank(b.Status.Category)
	})
	slices.SortStableFunc(fo.byStatus, func(a, b FlightGroup) int {
		return flightRank(a.Status.Category) - flightRank(b.Status.Category)
	})
	// A run's in-flight tickets, one group each, ahead of the status groups.
	var byRun []FlightGroup
	for _, name := range runOrder {
		g := FlightGroup{Run: name, Maker: runMaker[name]}
		g.Cards, g.Rest, g.More = split(runCards[name], FocusFlight)
		byRun = append(byRun, g)
	}
	fo.InFlight = append(byRun, slices.DeleteFunc(fo.InFlight, func(g FlightGroup) bool {
		return len(g.Cards) == 0
	})...)
	// The rows come in board order, so a stable sort by priority keeps it
	// within each priority.
	byPriority := func(a, b Card) int { return priorityRank(a.Priority) - priorityRank(b.Priority) }
	slices.SortStableFunc(next, byPriority)
	slices.SortStableFunc(mine, byPriority)
	fo.Next, fo.NextRest, fo.NextMore = split(append(mine, next...), FocusNext)
	slices.SortStableFunc(finished, func(a, b Card) int { return strings.Compare(b.StatusChangedAt, a.StatusChangedAt) })
	fo.Finished, fo.FinishedRest, fo.FinishedMore = split(finished, FocusFinished)
	if len(waiting) > 0 {
		if fo.Waiting, err = reasons(ctx, q, p, waiting); err != nil {
			return Focus{}, err
		}
	}
	return fo, nil
}

func split(cs []Card, n int) (shown, rest []Card, more int) {
	if len(cs) <= n {
		return cs, nil, 0
	}
	return cs[:n], cs[n:], len(cs) - n
}

// priorityRank orders priorities Urgent (1) to Low (4), then none (0).
func priorityRank(p int64) int {
	if p <= 0 {
		return 5
	}
	return int(p)
}

func flightRank(category string) int {
	if category == "in_progress" {
		return 0
	}
	return 1
}

// reasons says why each waiting card isn't ready, in two reads for the
// whole project.
func reasons(ctx context.Context, q *gen.Queries, p gen.Project, cards []Card) ([]Waiting, error) {
	blockRows, err := q.ListOpenBlockers(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	blockers := map[string][]string{}
	for _, r := range blockRows {
		k := core.TicketKey{Project: r.BlockerProject, Number: r.BlockerNumber}.String()
		blockers[r.TicketID] = append(blockers[r.TicketID], k)
	}
	// S-R3: a ticket under a blocked ancestor names the nearest one's
	// blockers (rows come nearest first).
	upRows, err := q.ListAncestorBlockers(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	epicBlockers := map[string][]string{}
	nearest := map[string]int64{}
	for _, r := range upRows {
		if d, seen := nearest[r.TicketID]; seen && r.Depth != d {
			continue
		}
		nearest[r.TicketID] = r.Depth
		k := core.TicketKey{Project: r.BlockerProject, Number: r.BlockerNumber}.String()
		epicBlockers[r.TicketID] = append(epicBlockers[r.TicketID], k)
	}
	parentRows, err := q.ListParentsWithOpenSubTickets(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	parents := make(map[string]bool, len(parentRows))
	for _, id := range parentRows {
		parents[id] = true
	}
	out := make([]Waiting, 0, len(cards))
	for _, k := range cards {
		var why []string
		if b := blockers[k.ID]; len(b) > 0 {
			why = append(why, "Blocked by "+strings.Join(b, ", "))
		}
		if b := epicBlockers[k.ID]; len(b) > 0 {
			why = append(why, "Its epic is blocked by "+strings.Join(b, ", "))
		}
		if parents[k.ID] {
			why = append(why, "Has open sub-tickets")
		}
		switch {
		case k.ClaimedBy != "":
			why = append(why, "Claimed by "+k.ClaimedBy)
		case k.Assignee != "":
			why = append(why, "Assigned to "+k.Assignee)
		}
		if k.Readiness != nil && len(k.Readiness.Reasons) > 0 {
			why = append(why, strings.Join(k.Readiness.Reasons, " "))
		}
		out = append(out, Waiting{Card: k, Reason: strings.Join(why, " · ")})
	}
	return out, nil
}
