package board_test

import (
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
)

// fixture: every priority, two assignees and none, two milestones (one with
// no due date) and none, closed tickets. Input order is board order (status
// position, then position), as LoadList's columns give it.
func arrangeCards() []board.Card {
	c := func(key, status, cat string, spos int64, pos float64, pri int64, aid, aname, mid, mname, mdue string) board.Card {
		return board.Card{
			Key: key, ProjectKey: "VAQ", StatusID: "s-" + status, Status: status, StatusCategory: cat,
			StatusPosition: spos, Position: pos, Priority: pri,
			AssigneeID: aid, Assignee: aname, MilestoneID: mid, Milestone: mname, MilestoneDue: mdue,
		}
	}
	return []board.Card{
		c("VAQ-1", "Backlog", "backlog", 1, 1, 0, "", "", "", "", ""),
		c("VAQ-2", "Todo", "todo", 2, 1, 3, "a-bob", "bob", "m-b", "Beta", ""),
		c("VAQ-3", "Todo", "todo", 2, 2, 1, "a-ann", "Ann", "m-a", "Alpha", "2026-12-01"),
		c("VAQ-4", "Doing", "in_progress", 3, 1, 2, "a-ann", "Ann", "m-a", "Alpha", "2026-12-01"),
		c("VAQ-5", "Doing", "in_progress", 3, 2, 4, "", "", "", "", ""),
		c("VAQ-6", "Done", "done", 4, 1, 1, "a-bob", "bob", "m-a", "Alpha", "2026-12-01"),
		c("VAQ-7", "Dropped", "cancelled", 5, 1, 0, "", "", "", "", ""),
	}
}

func ids(gs []board.Group) []string {
	var out []string
	for _, g := range gs {
		out = append(out, g.ID)
	}
	return out
}

func cardKeys(cs []board.Card) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Key)
	}
	return out
}

func TestArrangeGroups(t *testing.T) {
	cases := []struct {
		by     string
		ids    []string
		labels []string
		cards  [][]string
	}{
		{"", []string{"s-Backlog", "s-Todo", "s-Doing", "s-Done", "s-Dropped"},
			[]string{"Backlog", "Todo", "Doing", "Done", "Dropped"},
			[][]string{{"VAQ-1"}, {"VAQ-2", "VAQ-3"}, {"VAQ-4", "VAQ-5"}, {"VAQ-6"}, {"VAQ-7"}}},
		{"priority", []string{"priority:1", "priority:2", "priority:3", "priority:4", "priority:0", "done", "cancelled"},
			[]string{"Urgent", "High", "Medium", "Low", "No priority", "Done", "Cancelled"},
			[][]string{{"VAQ-3"}, {"VAQ-4"}, {"VAQ-2"}, {"VAQ-5"}, {"VAQ-1"}, {"VAQ-6"}, {"VAQ-7"}}},
		{"assignee", []string{"assignee:a-ann", "assignee:a-bob", "assignee:none", "done", "cancelled"},
			[]string{"Ann", "bob", "Unassigned", "Done", "Cancelled"},
			[][]string{{"VAQ-3", "VAQ-4"}, {"VAQ-2"}, {"VAQ-1", "VAQ-5"}, {"VAQ-6"}, {"VAQ-7"}}},
		{"milestone", []string{"milestone:m-a", "milestone:m-b", "milestone:none", "done", "cancelled"},
			[]string{"Alpha", "Beta", "No milestone", "Done", "Cancelled"},
			[][]string{{"VAQ-3", "VAQ-4"}, {"VAQ-2"}, {"VAQ-1", "VAQ-5"}, {"VAQ-6"}, {"VAQ-7"}}},
	}
	for _, tc := range cases {
		gs := board.Arrange(arrangeCards(), board.Arrangement{By: tc.by})
		if got := ids(gs); !slices.Equal(got, tc.ids) {
			t.Errorf("by %q: ids %v, want %v", tc.by, got, tc.ids)
			continue
		}
		for i, g := range gs {
			if g.Label != tc.labels[i] {
				t.Errorf("by %q: label %d = %q, want %q", tc.by, i, g.Label, tc.labels[i])
			}
			if got := cardKeys(g.Cards); !slices.Equal(got, tc.cards[i]) {
				t.Errorf("by %q: group %s cards %v, want %v", tc.by, g.ID, got, tc.cards[i])
			}
		}
	}
	gs := board.Arrange(arrangeCards(), board.Arrangement{By: "priority"})
	if !gs[5].Closed || !gs[6].Closed || gs[0].Closed {
		t.Errorf("closed flags: %v %v %v", gs[0].Closed, gs[5].Closed, gs[6].Closed)
	}
	if gs[0].Priority != 1 || gs[4].Priority != 0 || gs[5].Priority != -1 {
		t.Errorf("priorities: %d %d %d", gs[0].Priority, gs[4].Priority, gs[5].Priority)
	}
	st := board.Arrange(arrangeCards(), board.Arrangement{})
	if st[0].Category != "backlog" || !st[3].Closed || !st[4].Closed || st[1].Closed {
		t.Errorf("status groups: %+v", st)
	}
	if st[0].Priority != -1 {
		t.Errorf("status group priority = %d", st[0].Priority)
	}
	// A bad by is the default.
	if got := ids(board.Arrange(arrangeCards(), board.Arrangement{By: "bogus"})); got[0] != "s-Backlog" {
		t.Errorf("bogus by: %v", got)
	}
}

func TestArrangeSorts(t *testing.T) {
	// Four open cards in one status group, sorted each way.
	one := func() []board.Card {
		cs := slices.Clone(arrangeCards()[1:5])
		for i := range cs {
			cs[i].StatusID, cs[i].Status, cs[i].StatusCategory, cs[i].StatusPosition = "s-x", "X", "todo", 1
			cs[i].AssigneeID, cs[i].Assignee = "", ""
			cs[i].MilestoneID, cs[i].Milestone, cs[i].MilestoneDue = "", "", ""
			cs[i].Position = float64(i + 1)
		}
		// VAQ-2 p3 bob Beta (no due); VAQ-3 p1 Ann Alpha (due); VAQ-4 p2; VAQ-5 p4.
		cs[0].AssigneeID, cs[0].Assignee = "a-bob", "bob"
		cs[0].MilestoneID, cs[0].Milestone = "m-b", "Beta"
		cs[1].AssigneeID, cs[1].Assignee = "a-ann", "Ann"
		cs[1].MilestoneID, cs[1].Milestone, cs[1].MilestoneDue = "m-a", "Alpha", "2026-12-01"
		return cs
	}
	for sort, want := range map[string][]string{
		"":          {"VAQ-2", "VAQ-3", "VAQ-4", "VAQ-5"},
		"bogus":     {"VAQ-2", "VAQ-3", "VAQ-4", "VAQ-5"},
		"priority":  {"VAQ-3", "VAQ-4", "VAQ-2", "VAQ-5"},
		"status":    {"VAQ-2", "VAQ-3", "VAQ-4", "VAQ-5"},
		"assignee":  {"VAQ-3", "VAQ-2", "VAQ-4", "VAQ-5"},
		"milestone": {"VAQ-3", "VAQ-2", "VAQ-4", "VAQ-5"},
	} {
		gs := board.Arrange(one(), board.Arrangement{Sort: sort})
		if len(gs) != 1 {
			t.Fatalf("groups = %v", ids(gs))
		}
		if got := cardKeys(gs[0].Cards); !slices.Equal(got, want) {
			t.Errorf("sort %q: %v, want %v", sort, got, want)
		}
	}
	// Sort by status: category order, then status position, whatever the input order.
	cs := slices.Clone(arrangeCards()[1:5])
	for i := range cs {
		cs[i].AssigneeID, cs[i].Assignee = "a", "a"
	}
	cs[0], cs[3] = cs[3], cs[0]
	gs := board.Arrange(cs, board.Arrangement{By: "assignee", Sort: "status"})
	if got := cardKeys(gs[0].Cards); !slices.Equal(got, []string{"VAQ-2", "VAQ-3", "VAQ-4", "VAQ-5"}) {
		t.Errorf("sort status: %v", got)
	}
	// Sort inside a grouping: priority within the unassigned group.
	gs = board.Arrange(arrangeCards(), board.Arrangement{By: "assignee", Sort: "priority"})
	i := slices.IndexFunc(gs, func(g board.Group) bool { return g.ID == "assignee:none" })
	if got := cardKeys(gs[i].Cards); !slices.Equal(got, []string{"VAQ-5", "VAQ-1"}) {
		t.Errorf("unassigned by priority: %v", got)
	}
}

func TestArrangeSpanning(t *testing.T) {
	oth := arrangeCards()
	for i := range oth {
		oth[i].ProjectKey = "OTH"
		oth[i].Key = "OTH-" + oth[i].Key[4:]
		oth[i].StatusID = "o-" + oth[i].StatusID
		if oth[i].MilestoneID != "" {
			oth[i].MilestoneID = "o-" + oth[i].MilestoneID
		}
	}
	all := append(arrangeCards(), oth...)
	gs := board.Arrange(all, board.Arrangement{Spanning: true})
	want := []string{"category:backlog", "category:todo", "category:in_progress", "done", "cancelled"}
	if got := ids(gs); !slices.Equal(got, want) {
		t.Fatalf("ids %v, want %v", got, want)
	}
	if gs[1].Label != "Todo" {
		t.Errorf("label %q", gs[1].Label)
	}
	// Within a group: project key first, then board order.
	if got := cardKeys(gs[1].Cards); !slices.Equal(got, []string{"OTH-2", "OTH-3", "VAQ-2", "VAQ-3"}) {
		t.Errorf("todo group: %v", got)
	}
	ms := board.Arrange(all, board.Arrangement{Spanning: true, By: "milestone"})
	want = []string{"milestone:o-m-a", "milestone:m-a", "milestone:o-m-b", "milestone:m-b", "milestone:none", "done", "cancelled"}
	if got := ids(ms); !slices.Equal(got, want) {
		t.Fatalf("milestone ids %v, want %v", got, want)
	}
	if ms[0].Label != "OTH \u00b7 Alpha" || ms[1].Label != "VAQ \u00b7 Alpha" {
		t.Errorf("labels %q %q", ms[0].Label, ms[1].Label)
	}
}
