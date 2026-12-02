// Package board builds the board and list views of a project: its tickets
// grouped into status columns, narrowed by a Filter, with each card's
// readiness and the milestones' progress (the Milestone menu and the
// strip naming the milestone the board is filtered to). A board column
// shows at most ColumnCap cards (VAQ-367).
//
// It also builds the other read models the pages draw: LoadFocus
// (focus.go: Next, Waiting with its reason, In flight by run then by
// status, Finished), LoadList, LoadNow (now.go: the live agent sessions,
// for the sidebar's Now group and Working now), LoadLive (live.go: Live's
// Waiting on you, Working now and Stream), LoadProjectStats (stats.go: the
// projects page), LoadProjectLinks (projectlinks.go) and LoadStopped
// (stopped.go: where a project's work stopped, VAQ-346). Each reads in a
// fixed number of queries however many projects, tickets or sessions there
// are; TestProjectsStatsOneQuery counts them for the projects page.
//
// A card is Ready by the board's rule, which the queries decide
// (ListBoardTickets, ListBoardReadyTickets; see board.sql): a todo,
// unassigned, unclaimed, with no open blocker, no open sub-ticket and no
// open ancestor blocked from outside its own subtree (ruling S-R3, at most
// readiness.MaxDepth levels; keep the two equal). With the workflow on,
// every todo card is also gated by one readiness.CheckAll batch, and Ready
// needs both. TestProjectStats holds the stats' ready count equal to the
// board's. The Filter lives in the query string (ParseFilter, With).
//
// The list groups and sorts (arrange.go: Arrange; group ids category:,
// priority:N, assignee:, milestone:, done and cancelled; Filter.By and Sort,
// which Active ignores) and spans projects (Filter.Projects, at most
// MaxProjects, 50; span.go's LoadSpanning, one LoadList per project, AB-R7).
// An epic is ready (epic_ready in ListBoardTickets) when every open
// sub-ticket is unassigned, unclaimed and blocked only from inside (VAQ-256,
// VAQ-259).
package board

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// DoneWindow is how far back the board's done columns reach.
const DoneWindow = 7 * 24 * time.Hour

// ColumnCap is how many cards a board column, or an opened rail, shows
// (VAQ-367); the rest are in the list, which the column links to.
const ColumnCap = 20

// Card is one ticket on the board or in the list.
type Card struct {
	ID                     string // the ticket's id, for the Focus view's reasons
	Key, Title, Assignee   string
	AssigneeIsAgent, Ready bool
	// AssigneeID and ClaimantID are the actors' ids, for their avatars.
	AssigneeID, ClaimantID string
	Priority, Version      int64
	Tags                   []string
	// ClaimedBy is the claimant's name while a claim is held (it may have
	// lapsed and not yet been swept); ClaimExpiresAt its lease's end, as stored.
	ClaimedBy, ClaimExpiresAt string
	ClaimantIsAgent           bool
	// With the project's agent workflow on: Tier is the ticket's tier,
	// Readiness the workflow's gate for a todo ticket (nil otherwise), and
	// Ready needs it too. With it off, both are empty and Ready is the
	// board's rule alone.
	Tier      string
	Readiness *readiness.Readiness
	// StatusChangedAt is when the ticket last changed status, as stored;
	// When the Focus view's day for a finished card ("today", "Mon").
	StatusChangedAt, When string
	// Run is the name of the ticket's unmerged run, "" for none (W-R21);
	// RunMaker its maker, for Focus's group header.
	Run, RunMaker string
	// For the list's grouping and sorting (AB-R5): the ticket's milestone
	// (id, name, due day as stored; "" for none), its status (id, name,
	// category and position), its board position and its project's key.
	MilestoneID, Milestone, MilestoneDue string
	StatusID, Status, StatusCategory     string
	StatusPosition                       int64
	Position                             float64
	ProjectKey                           string
	// Spanning marks a card of a list across projects (AB-R7): its row
	// shows the full key.
	Spanning bool
	// Criteria counts the ticket's acceptance criteria (VAQ-331), nil for
	// a ticket with none.
	Criteria *CriteriaCount
}

// CriteriaCount is a card's acceptance criteria: how many are met or
// waived (Done) of how many (Total), removed ones left out.
type CriteriaCount struct{ Done, Total int64 }

// Column is one status and its cards, top to bottom. On the board Cards
// holds at most ColumnCap of the Total matching cards (a done column's
// Total counts only those within DoneWindow); in the list Total is unset.
type Column struct {
	Status gen.Status
	Cards  []Card
	Total  int // the board: matching cards before the cap
	Older  int // done columns on the board: cards hidden as older than DoneWindow
}

// Capped reports whether the board shows fewer of the column's cards
// than match.
func (c Column) Capped() bool { return c.Total > len(c.Cards) }

// MilestoneProgress is a milestone and how far along it is: one item of
// the Milestone menu, and the board's strip when it is filtered to it.
type MilestoneProgress struct {
	ID, Name, Due string
	Done, Total   int64
}

// Board is a project's board.
type Board struct {
	Project     gen.Project
	Filter      Filter
	Active      []Column            // todo, in progress, in review and done statuses, in order
	Rails       []Column            // backlog and cancelled statuses, in order
	Milestones  []MilestoneProgress // the open ones, and the filter's even when closed
	NoMilestone int64               // open tickets without a milestone
	// Tags is every tag on the project's tickets, sorted, whatever the
	// filter: the filter bar's tag menu.
	Tags []string
}

func isRail(category string) bool { return category == "backlog" || category == "cancelled" }

// Load builds the board as of now. The board has no category filter (its
// columns are the categories), so f.Category and f.Status are ignored and
// dropped.
func Load(ctx context.Context, q *gen.Queries, files readiness.Files, p gen.Project, owner gen.Actor, f Filter, now time.Time) (Board, error) {
	f.Category, f.Status = "", ""
	cols, tags, err := columns(ctx, q, files, p, owner, f, now)
	if err != nil {
		return Board{}, err
	}
	for i := range cols {
		capColumn(&cols[i])
	}
	if err := criteriaCounts(ctx, q, cols); err != nil {
		return Board{}, err
	}
	b := Board{Project: p, Filter: f, Tags: tags}
	for _, c := range cols {
		if isRail(c.Status.Category) {
			b.Rails = append(b.Rails, c)
		} else {
			b.Active = append(b.Active, c)
		}
	}
	progress, err := q.ListMilestoneProgress(ctx, p.ID)
	if err != nil {
		return b, err
	}
	for _, m := range progress {
		if m.ClosedAt.Valid && m.ID != f.Milestone {
			continue
		}
		mp := MilestoneProgress{ID: m.ID, Name: m.Name, Done: m.Done, Total: m.Total}
		if m.DueOn.Valid {
			mp.Due = timefmt.Day(m.DueOn.String)
		}
		b.Milestones = append(b.Milestones, mp)
	}
	if b.NoMilestone, err = q.CountOpenWithoutMilestone(ctx, p.ID); err != nil {
		return b, err
	}
	return b, nil
}

// LoadList is every status column with every matching card: nothing folded
// or hidden by age; and, as Board.Tags, every tag on the project's tickets.
func LoadList(ctx context.Context, q *gen.Queries, files readiness.Files, p gen.Project, owner gen.Actor, f Filter) ([]Column, []string, error) {
	cols, tags, err := columns(ctx, q, files, p, owner, f, time.Time{})
	if err != nil {
		return nil, nil, err
	}
	if err := criteriaCounts(ctx, q, cols); err != nil {
		return nil, nil, err
	}
	return cols, tags, nil
}

// columns groups the filtered tickets by status, keeping only the filter's
// category's statuses when it names one. A non-zero now hides done
// cards older than DoneWindow, counting them in Older. It also gives every
// tag on the project's tickets, sorted, read with the cards' tags.
func columns(ctx context.Context, q *gen.Queries, files readiness.Files, p gen.Project, owner gen.Actor, f Filter, now time.Time) ([]Column, []string, error) {
	statuses, err := q.ListStatuses(ctx, p.ID)
	if err != nil {
		return nil, nil, err
	}
	pr := params(p, owner, f)
	if f.Tag != "" {
		// The filter may be spelled in another case or normalisation than
		// the stored tag (SQLite folds only ASCII), so use the stored name.
		known, err := q.ListTags(ctx)
		if err != nil {
			return nil, nil, err
		}
		if i := slices.IndexFunc(known, func(k gen.Tag) bool { return core.SameTag(k.Name, f.Tag) }); i >= 0 {
			pr.Tag = sql.NullString{String: known[i].Name, Valid: true}
		}
	}
	rows, err := q.ListBoardTickets(ctx, pr)
	if err != nil {
		return nil, nil, err
	}
	tagRows, err := q.ListProjectTicketTags(ctx, p.ID)
	if err != nil {
		return nil, nil, err
	}
	tags := map[string][]string{}
	seen := map[string]bool{}
	var names []string
	for _, r := range tagRows {
		tags[r.TicketID] = append(tags[r.TicketID], r.Name)
		if !seen[r.Name] {
			seen[r.Name] = true
			names = append(names, r.Name)
		}
	}
	slices.Sort(names)
	if f.Category != "" {
		statuses = slices.DeleteFunc(statuses, func(s gen.Status) bool { return s.Category != f.Category })
	}
	if f.Status != "" {
		statuses = slices.DeleteFunc(statuses, func(s gen.Status) bool { return s.ID != f.Status })
	}
	cols := make([]Column, len(statuses))
	index := map[string]int{}
	for i, s := range statuses {
		cols[i].Status = s
		index[s.ID] = i
	}
	cutoff := now.Add(-DoneWindow)
	workflow := p.Workflow == 1
	todo := map[string]cardAt{} // with the workflow on: the todo cards, by ticket id
	for _, r := range rows {
		i, ok := index[r.StatusID]
		if !ok {
			continue // another category
		}
		c := &cols[i]
		s := c.Status
		if !now.IsZero() && r.StatusCategory == "done" {
			if at, err := timefmt.Parse(r.StatusChangedAt); err == nil && at.Before(cutoff) {
				c.Older++
				continue
			}
		}
		c.Cards = append(c.Cards, Card{
			ID:              r.ID,
			StatusChangedAt: r.StatusChangedAt,
			Key:             core.TicketKey{Project: p.Key, Number: r.Number}.String(),
			Title:           r.Title,
			Assignee:        r.AssigneeName,
			AssigneeID:      r.AssigneeID,
			ClaimantID:      r.ClaimantID,
			AssigneeIsAgent: r.AssigneeKind == "agent",
			Ready:           r.Ready,
			Priority:        r.Priority,
			Version:         r.Version,
			Tags:            tags[r.ID],
			ClaimedBy:       r.ClaimantName,
			ClaimExpiresAt:  r.ClaimExpiresAt,
			ClaimantIsAgent: r.ClaimantKind == "agent",
			Run:             r.RunName,
			RunMaker:        r.RunMaker,
			MilestoneID:     r.MilestoneID,
			Milestone:       r.MilestoneName,
			MilestoneDue:    r.MilestoneDue,
			StatusID:        s.ID,
			Status:          s.Name,
			StatusCategory:  s.Category,
			StatusPosition:  s.Position,
			Position:        r.Position,
			ProjectKey:      p.Key,
		})
		if workflow {
			c.Cards[len(c.Cards)-1].Tier = r.Tier
			if r.StatusCategory == "todo" {
				todo[r.ID] = cardAt{i, len(c.Cards) - 1}
			}
		}
	}
	if len(todo) > 0 {
		if err := gate(ctx, q, files, cols, todo); err != nil {
			return nil, nil, err
		}
	}
	return cols, names, nil
}

// capColumn keeps at most ColumnCap of c's cards, counting them all in
// Total. A column keeps its top ones; a done column keeps its newest (by
// status change), still in board order, since a ticket that turns done
// goes to the column's end.
func capColumn(c *Column) {
	c.Total = len(c.Cards)
	if c.Total <= ColumnCap {
		return
	}
	if c.Status.Category != "done" {
		c.Cards = c.Cards[:ColumnCap]
		return
	}
	order := make([]int, len(c.Cards))
	for i := range order {
		order[i] = i
	}
	// Stamps are fixed-width UTC (timefmt.Layout), so they sort as strings.
	slices.SortStableFunc(order, func(a, b int) int {
		return strings.Compare(c.Cards[b].StatusChangedAt, c.Cards[a].StatusChangedAt)
	})
	keep := order[:ColumnCap]
	slices.Sort(keep)
	cards := make([]Card, 0, ColumnCap)
	for _, i := range keep {
		cards = append(cards, c.Cards[i])
	}
	c.Cards = cards
}

// criteriaCounts gives every card in cols its criteria count, in one
// read (Focus's rows don't show it, so LoadFocus doesn't read it).
func criteriaCounts(ctx context.Context, q *gen.Queries, cols []Column) error {
	var cards []*Card
	for i := range cols {
		for j := range cols[i].Cards {
			cards = append(cards, &cols[i].Cards[j])
		}
	}
	return countCriteria(ctx, q, cards)
}

// countCriteria gives each of cards its criteria count, in one read.
func countCriteria(ctx context.Context, q *gen.Queries, cards []*Card) error {
	at := map[string]*Card{}
	for _, k := range cards {
		at[k.ID] = k
	}
	if len(at) == 0 {
		return nil
	}
	ids := make([]string, 0, len(at))
	for id := range at {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	rows, err := q.CriteriaCounts(ctx, ids)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if k := at[r.TicketID]; k != nil && r.Total > 0 {
			k.Criteria = &CriteriaCount{Done: r.MetOrWaived, Total: r.Total}
		}
	}
	return nil
}

// cardAt is a card's place in the columns.
type cardAt struct{ col, card int }

// gate applies the agent workflow's readiness to the todo cards at, in
// one batch.
func gate(ctx context.Context, q *gen.Queries, files readiness.Files, cols []Column, at map[string]cardAt) error {
	ids := make([]string, 0, len(at))
	for id := range at {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	got, err := readiness.CheckAll(ctx, q, files, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		rd, ok := got[id]
		if !ok {
			continue
		}
		k := &cols[at[id].col].Cards[at[id].card]
		k.Readiness = &rd
		k.Ready = k.Ready && rd.Ready
	}
	return nil
}

func params(p gen.Project, owner gen.Actor, f Filter) gen.ListBoardTicketsParams {
	str := func(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
	pr := gen.ListBoardTicketsParams{ProjectID: p.ID, Tag: str(f.Tag), AssigneeID: str(f.Assignee)}
	if f.Mine {
		pr.AssigneeID = str(owner.ID)
	}
	if f.Agents {
		pr.AssigneeKind = str("agent")
	}
	if f.Priority >= 0 {
		pr.Priority = sql.NullInt64{Int64: f.Priority, Valid: true}
	}
	switch f.Milestone {
	case "":
	case "none":
		pr.NoMilestone = true
	default:
		pr.MilestoneID = str(f.Milestone)
	}
	return pr
}
