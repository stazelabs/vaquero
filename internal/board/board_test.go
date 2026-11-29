package board_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
)

type env struct {
	d     dbtest.DB
	c     *core.Core
	owner gen.Actor
	p     gen.Project
	st    map[string]gen.Status
	now   time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{d: dbtest.New(t), now: t0, st: map[string]gen.Status{}}
	e.c = core.New(e.d.W, func() time.Time { return e.now })
	var err error
	if e.owner, err = e.c.EnsureOwner(ctx); err != nil {
		t.Fatal(err)
	}
	if e.p, err = e.c.CreateProject(ctx, e.owner.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"}); err != nil {
		t.Fatal(err)
	}
	ss, _ := e.d.RQ.ListStatuses(ctx, e.p.ID)
	for _, s := range ss {
		e.st[s.Name] = s
	}
	return e
}

func (e *env) ticket(t *testing.T, in core.TicketInput) gen.Ticket {
	t.Helper()
	tk, err := e.c.CreateTicket(ctx, e.owner.ID, e.p.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func (e *env) load(t *testing.T, f board.Filter) board.Board {
	t.Helper()
	b, err := board.Load(ctx, e.d.RQ, nil, e.p, e.owner, f, e.now)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func names(cols []board.Column) []string {
	var out []string
	for _, c := range cols {
		out = append(out, c.Status.Name)
	}
	return out
}

func titles(c board.Column) []string {
	var out []string
	for _, k := range c.Cards {
		out = append(out, k.Title)
	}
	return out
}

func any_() board.Filter { return board.Filter{Priority: -1} }

func TestLoadSplitsActiveAndRails(t *testing.T) {
	e := newEnv(t)
	b := e.load(t, any_())
	if got := names(b.Active); len(got) != 4 || got[0] != "Todo" || got[3] != "Done" {
		t.Fatalf("active %v", got)
	}
	if got := names(b.Rails); len(got) != 2 || got[0] != "Backlog" || got[1] != "Cancelled" {
		t.Fatalf("rails %v", got)
	}
}

func TestCardsCarryFields(t *testing.T) {
	e := newEnv(t)
	e.ticket(t, core.TicketInput{Title: "Build", Priority: 1, Tags: []string{"ui"}, AssigneeID: e.owner.ID})
	e.ticket(t, core.TicketInput{Title: "Ready one"})
	cards := e.load(t, any_()).Active[0].Cards
	if len(cards) != 2 {
		t.Fatalf("%d cards", len(cards))
	}
	c := cards[0]
	if c.Key != "VAQ-1" || c.Priority != 1 || c.Assignee != "Owner" || c.AssigneeIsAgent || c.Ready || len(c.Tags) != 1 || c.Tags[0] != "ui" {
		t.Fatalf("%+v", c)
	}
	if !cards[1].Ready {
		t.Fatal("unassigned todo ticket not ready")
	}
}

func TestDoneWindowHidesOld(t *testing.T) {
	e := newEnv(t)
	e.ticket(t, core.TicketInput{Title: "old", StatusID: e.st["Done"].ID})
	e.now = t0.Add(8 * 24 * time.Hour)
	e.ticket(t, core.TicketInput{Title: "new", StatusID: e.st["Done"].ID})
	done := e.load(t, any_()).Active[3]
	if got := titles(done); len(got) != 1 || got[0] != "new" || done.Older != 1 {
		t.Fatalf("%v older=%d", got, done.Older)
	}
	list, _, err := board.LoadList(ctx, e.d.RQ, nil, e.p, e.owner, any_())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Status.Name == "Done" && len(c.Cards) != 2 {
			t.Fatalf("list hides done: %v", titles(c))
		}
	}
}

func TestLoadAppliesFilters(t *testing.T) {
	e := newEnv(t)
	e.ticket(t, core.TicketInput{Title: "mine", AssigneeID: e.owner.ID})
	e.ticket(t, core.TicketInput{Title: "tagged", Tags: []string{"ui"}, Priority: 3})
	count := func(f board.Filter) int {
		n := 0
		for _, c := range e.load(t, f).Active {
			n += len(c.Cards)
		}
		return n
	}
	for name, tc := range map[string]struct {
		f    board.Filter
		want int
	}{
		"any":      {any_(), 2},
		"mine":     {any_().With("mine", "1"), 1},
		"agents":   {any_().With("agents", "1"), 0},
		"tag":      {any_().With("tag", "UI"), 1},
		"priority": {any_().With("priority", "3"), 1},
		"none":     {any_().With("milestone", "none"), 2},
		"garbage":  {any_().With("milestone", "garbage"), 0},
		"nosuch":   {any_().With("tag", "no-such-tag"), 0},
	} {
		if got := count(tc.f); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

func TestMilestonePanelCounts(t *testing.T) {
	e := newEnv(t)
	m, _ := e.c.CreateMilestone(ctx, e.owner.ID, e.p.ID, core.MilestoneInput{Name: "Beta", DueOn: "2026-12-15"})
	closed, _ := e.c.CreateMilestone(ctx, e.owner.ID, e.p.ID, core.MilestoneInput{Name: "Alpha"})
	_ = e.c.SetMilestoneClosed(ctx, e.owner.ID, closed.ID, true)
	e.ticket(t, core.TicketInput{Title: "a", MilestoneID: m.ID, StatusID: e.st["Done"].ID})
	e.ticket(t, core.TicketInput{Title: "b", MilestoneID: m.ID})
	e.ticket(t, core.TicketInput{Title: "c"})
	b := e.load(t, any_())
	if len(b.Milestones) != 1 || b.Milestones[0].Name != "Beta" || b.Milestones[0].Done != 1 || b.Milestones[0].Total != 2 || b.Milestones[0].Due != "Dec 15, 2026" {
		t.Fatalf("%+v", b.Milestones)
	}
	if b.NoMilestone != 1 {
		t.Fatalf("no milestone %d", b.NoMilestone)
	}
}

// The tag filter folds case and normalisation like tag creation does.
func TestTagFilterFoldsUnicode(t *testing.T) {
	e := newEnv(t)
	e.ticket(t, core.TicketInput{Title: "schooled", Tags: []string{"école"}})
	for _, tag := range []string{"École", "ÉCOLE", "école"} {
		n := 0
		for _, c := range e.load(t, any_().With("tag", tag)).Active {
			n += len(c.Cards)
		}
		if n != 1 {
			t.Errorf("tag %q found %d tickets, want 1", tag, n)
		}
	}
}

// A tag filter naming a tag that doesn't exist shows nothing, never
// everything: not on the board's columns or rails, not in the list.
func TestUnknownTagFilterShowsNothing(t *testing.T) {
	e := newEnv(t)
	e.ticket(t, core.TicketInput{Title: "tagged", Tags: []string{"ui"}})
	e.ticket(t, core.TicketInput{Title: "plain"})
	e.ticket(t, core.TicketInput{Title: "later", StatusID: e.st["Backlog"].ID})
	e.ticket(t, core.TicketInput{Title: "dropped", StatusID: e.st["Cancelled"].ID})
	count := func(cols []board.Column) int {
		n := 0
		for _, c := range cols {
			n += len(c.Cards)
		}
		return n
	}
	if b := e.load(t, any_()); count(b.Active)+count(b.Rails) != 4 {
		t.Fatalf("unfiltered: %d active, %d on rails", count(b.Active), count(b.Rails))
	}
	f := any_().With("tag", "no-such-tag")
	b := e.load(t, f)
	if n, r := count(b.Active), count(b.Rails); n != 0 || r != 0 {
		t.Fatalf("board: %d active, %d on rails", n, r)
	}
	list, _, err := board.LoadList(ctx, e.d.RQ, nil, e.p, e.owner, f)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(list); n != 0 {
		t.Fatalf("list: %d cards", n)
	}
}

// VAQ-126: a status added later sits with its category on the board.
func TestBoardColumnsFollowStatusOrder(t *testing.T) {
	e := newEnv(t)
	for _, s := range [][2]string{{"Building", "in_progress"}, {"Needs decision", "backlog"}} {
		if _, err := e.c.CreateStatus(ctx, e.owner.ID, e.p.ID, s[0], s[1]); err != nil {
			t.Fatal(err)
		}
	}
	b := e.load(t, any_())
	got, want := names(b.Active), []string{"Todo", "In progress", "Building", "In review", "Done"}
	if len(got) != len(want) {
		t.Fatalf("active %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("active %v, want %v", got, want)
		}
	}
	if rails := names(b.Rails); len(rails) != 3 || rails[0] != "Backlog" || rails[1] != "Needs decision" || rails[2] != "Cancelled" {
		t.Fatalf("rails %v", rails)
	}
}

// The board, Focus and list give every tag on the project's tickets once,
// sorted, whatever the filter, read with the cards' own tags.
func TestViewsGiveProjectTags(t *testing.T) {
	e := newEnv(t)
	e.ticket(t, core.TicketInput{Title: "a", Tags: []string{"ui", "api"}})
	e.ticket(t, core.TicketInput{Title: "b", Tags: []string{"ui"}})
	e.ticket(t, core.TicketInput{Title: "c", Tags: []string{"docs"}})
	f := any_()
	f.Tag = "docs"
	want := "api docs ui"
	if b := e.load(t, f); strings.Join(b.Tags, " ") != want {
		t.Errorf("board %v", b.Tags)
	}
	fo, err := board.LoadFocus(ctx, e.d.RQ, nil, e.p, e.owner, f, e.now)
	if err != nil || strings.Join(fo.Tags, " ") != want {
		t.Errorf("focus %v %v", fo.Tags, err)
	}
	_, tags, err := board.LoadList(ctx, e.d.RQ, nil, e.p, e.owner, f)
	if err != nil || strings.Join(tags, " ") != want {
		t.Errorf("list %v %v", tags, err)
	}
}

// TestCardRunMark: a ticket in an unmerged run carries its name; one in no
// run carries none (W-R21).
func TestCardRunMark(t *testing.T) {
	e := newEnv(t)
	a := e.ticket(t, core.TicketInput{Title: "in run"})
	e.ticket(t, core.TicketInput{Title: "alone"})
	if _, err := e.c.CreateRun(ctx, e.owner.ID, e.p.ID, core.RunInput{Name: "run-w", TicketIDs: []string{a.ID}}); err != nil {
		t.Fatal(err)
	}
	b := e.load(t, board.Filter{})
	got := map[string]string{}
	for _, c := range append(b.Active, b.Rails...) {
		for _, k := range c.Cards {
			got[k.Key] = k.Run
		}
	}
	if got["VAQ-1"] != "run-w" || got["VAQ-2"] != "" {
		t.Fatalf("runs %v", got)
	}
}

// TestStatusFilter: the list keeps only that status's group; Focus and the
// board drop the filter, as they drop the category; another project's id
// matches nothing.
func TestStatusFilter(t *testing.T) {
	e := newEnv(t)
	e.ticket(t, core.TicketInput{Title: "reviewing", StatusID: e.st["In review"].ID})
	e.ticket(t, core.TicketInput{Title: "todo one"})
	f := any_().With("status", e.st["In review"].ID)
	list, _, err := board.LoadList(ctx, e.d.RQ, nil, e.p, e.owner, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Status.Name != "In review" || len(list[0].Cards) != 1 {
		t.Fatalf("list: %v", names(list))
	}
	b := e.load(t, f)
	if b.Filter.Status != "" || len(b.Active) < 2 {
		t.Fatalf("board kept it: %+v", b.Filter)
	}
	fo, err := board.LoadFocus(ctx, e.d.RQ, nil, e.p, e.owner, f, e.now)
	if err != nil || fo.Filter.Status != "" {
		t.Fatalf("focus kept it: %+v %v", fo.Filter, err)
	}
	list, _, err = board.LoadList(ctx, e.d.RQ, nil, e.p, e.owner, any_().With("status", "01OTHERPROJECTSTATUS"))
	if err != nil || len(list) != 0 {
		t.Fatalf("other id: %v %v", names(list), err)
	}
}
