package board

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/core"
)

// Arrangement says how the list groups and orders its cards (ruling AB-R5).
type Arrangement struct {
	By, Sort string // "" means status and board order
	Spanning bool   // several projects: status groups by category (AB-R7)
}

// Group is one disclosure of the list.
type Group struct {
	ID, Label string // AB-R11 ids; "Urgent", "Unassigned", "VAQ · 2 Seat and loop"
	Category  string // a status group's category, for its icon and tint; "" otherwise
	Priority  int64  // a priority group's priority, for its icon; -1 otherwise
	Closed    bool   // done or cancelled: closed and paged
	Cards     []Card
}

// The fields By and Sort take.
const (
	ByStatus    = "status"
	ByPriority  = "priority"
	ByAssignee  = "assignee"
	ByMilestone = "milestone"
)

// validBy and validSort say whether s names a grouping or an order; "" and
// "status" are the default grouping.
func validBy(s string) bool {
	return s == ByPriority || s == ByAssignee || s == ByMilestone
}

func validSort(s string) bool {
	return s == ByPriority || s == ByStatus || s == ByAssignee || s == ByMilestone
}

var categoryWords = map[string]string{
	"backlog": "Backlog", "todo": "Todo", "in_progress": "In progress",
	"in_review": "In review", "done": "Done", "cancelled": "Cancelled",
}

var priorityWords = []string{"No priority", "Urgent", "High", "Medium", "Low"}

func closed(category string) bool { return category == "done" || category == "cancelled" }

func categoryIndex(c string) int {
	if i := slices.Index(core.Categories, c); i >= 0 {
		return i
	}
	return len(core.Categories)
}

// listPriorityRank orders Urgent to Low, then none.
func listPriorityRank(p int64) int64 {
	if p <= 0 || p > 4 {
		return 5
	}
	return p
}

func fold(s string) string {
	return strings.ToLower(norm.NFC.String(s))
}

// Arrange groups and orders cards, which must be in board order (status
// position, then position: the concatenation of LoadList's columns). It
// keeps no empty group. Ties in any order fall back to board order, and
// across projects to the project key first.
func Arrange(cards []Card, a Arrangement) []Group {
	by := a.By
	if !validBy(by) {
		by = ByStatus
	}
	sort := a.Sort
	if !validSort(sort) {
		sort = ""
	}
	cards = slices.Clone(cards)
	slices.SortStableFunc(cards, boardOrder)

	var groups []Group
	at := map[string]int{}
	add := func(g Group, c Card) {
		i, ok := at[g.ID]
		if !ok {
			i = len(groups)
			at[g.ID] = i
			groups = append(groups, g)
		}
		groups[i].Cards = append(groups[i].Cards, c)
	}
	for _, c := range cards {
		if by != ByStatus && closed(c.StatusCategory) {
			add(Group{ID: c.StatusCategory, Label: categoryWords[c.StatusCategory], Category: c.StatusCategory, Priority: -1, Closed: true}, c)
			continue
		}
		switch by {
		case ByPriority:
			p := c.Priority
			if p < 0 || p > 4 {
				p = 0
			}
			add(Group{ID: "priority:" + strconv.FormatInt(p, 10), Label: priorityWords[p], Priority: p}, c)
		case ByAssignee:
			if c.AssigneeID == "" {
				add(Group{ID: "assignee:none", Label: "Unassigned", Priority: -1}, c)
			} else {
				add(Group{ID: "assignee:" + c.AssigneeID, Label: c.Assignee, Priority: -1}, c)
			}
		case ByMilestone:
			if c.MilestoneID == "" {
				add(Group{ID: "milestone:none", Label: "No milestone", Priority: -1}, c)
				break
			}
			label := c.Milestone
			if a.Spanning {
				label = c.ProjectKey + " · " + c.Milestone
			}
			add(Group{ID: "milestone:" + c.MilestoneID, Label: label, Priority: -1}, c)
		default:
			if a.Spanning {
				id := "category:" + c.StatusCategory
				if closed(c.StatusCategory) {
					id = c.StatusCategory
				}
				add(Group{ID: id, Label: categoryWords[c.StatusCategory], Category: c.StatusCategory, Priority: -1, Closed: closed(c.StatusCategory)}, c)
			} else {
				add(Group{ID: c.StatusID, Label: c.Status, Category: c.StatusCategory, Priority: -1, Closed: closed(c.StatusCategory)}, c)
			}
		}
	}
	// Group order: the field's own rules, ties by first appearance (board order).
	first := map[string]Card{}
	for _, g := range groups {
		first[g.ID] = g.Cards[0]
	}
	slices.SortStableFunc(groups, func(x, y Group) int {
		if x.Closed != y.Closed {
			if x.Closed {
				return 1
			}
			return -1
		}
		if x.Closed { // done before cancelled
			return cmp.Compare(categoryIndex(x.Category), categoryIndex(y.Category))
		}
		cx, cy := first[x.ID], first[y.ID]
		switch by {
		case ByPriority:
			return cmp.Compare(listPriorityRank(x.Priority), listPriorityRank(y.Priority))
		case ByAssignee:
			return byAssignee(cx, cy)
		case ByMilestone:
			return byMilestone(cx, cy)
		}
		if a.Spanning {
			return cmp.Compare(categoryIndex(cx.StatusCategory), categoryIndex(cy.StatusCategory))
		}
		return cmp.Or(cmp.Compare(cx.StatusPosition, cy.StatusPosition), cmp.Compare(x.ID, y.ID))
	})
	if sort != "" {
		for i := range groups {
			slices.SortStableFunc(groups[i].Cards, func(x, y Card) int {
				switch sort {
				case ByPriority:
					return cmp.Compare(listPriorityRank(x.Priority), listPriorityRank(y.Priority))
				case ByStatus:
					return cmp.Compare(categoryIndex(x.StatusCategory), categoryIndex(y.StatusCategory))
				case ByAssignee:
					return byAssignee(x, y)
				}
				return byMilestone(x, y)
			})
		}
	}
	return groups
}

// boardOrder is the default order: project key, status position, position.
func boardOrder(x, y Card) int {
	return cmp.Or(
		cmp.Compare(x.ProjectKey, y.ProjectKey),
		cmp.Compare(x.StatusPosition, y.StatusPosition),
		cmp.Compare(x.Position, y.Position),
	)
}

// byAssignee orders by shown name, case folded, unassigned last.
func byAssignee(x, y Card) int {
	if (x.AssigneeID == "") != (y.AssigneeID == "") {
		if x.AssigneeID == "" {
			return 1
		}
		return -1
	}
	return cmp.Or(cmp.Compare(fold(x.Assignee), fold(y.Assignee)), cmp.Compare(x.AssigneeID, y.AssigneeID))
}

// byMilestone orders by due date (none last), then name, no milestone last.
func byMilestone(x, y Card) int {
	if (x.MilestoneID == "") != (y.MilestoneID == "") {
		if x.MilestoneID == "" {
			return 1
		}
		return -1
	}
	if (x.MilestoneDue == "") != (y.MilestoneDue == "") {
		if x.MilestoneDue == "" {
			return 1
		}
		return -1
	}
	return cmp.Or(cmp.Compare(x.MilestoneDue, y.MilestoneDue), cmp.Compare(fold(x.Milestone), fold(y.Milestone)), cmp.Compare(x.ProjectKey, y.ProjectKey), cmp.Compare(x.MilestoneID, y.MilestoneID))
}
