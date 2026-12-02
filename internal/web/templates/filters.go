package templates

import (
	"slices"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
)

// FilterBar is the filter row shared by Focus, the board and the list:
// Mine and Agents chips, then Priority, Milestone and Tags menus (and a
// Status menu with Categories, the list's), then a removable chip per
// active filter.
type FilterBar struct {
	Base   string // the page's address, without a query
	Filter board.Filter
	Tags   []string // every tag in the project, sorted
	// Milestones are the Milestone menu's: the open ones, and the filter's
	// even when closed, each with its due day and progress (VAQ-372).
	// NoMilestone counts the open tickets without one, for "No milestone ·
	// N open"; -1 where the page didn't read it (Focus, the list).
	Milestones  []board.MilestoneProgress
	NoMilestone int64
	Categories  bool
	// AssigneeName names the assignee filter's actor (it is set only from
	// an address); "" shows the filter as "Assignee".
	AssigneeName string
	// StatusName names the status filter (the list only): the status's
	// name, "Unknown" for an id the project lacks.
	StatusName string
	// Arrange adds the Group and Sort menus: the list's (AB-R5).
	Arrange bool
	// Spanning is a list across projects (AB-R7): no Milestone menu, and
	// the Projects menu toggles projects in and out. ProjectChoices are the
	// projects the menu offers (not archived, plus any the filter names);
	// CurrentProject is the project id of a single project's list.
	Spanning       bool
	ProjectChoices []ProjectChoice
	CurrentProject string
	// InView says Base is a saved view's address (AB-R9), whose bare form
	// is the stored query: every link carries a query, an empty one as a
	// bare "?", and the Projects menu stays on the view.
	InView bool
	// Save is the Save view menu, drawn on every list (AB-R9).
	Save SaveView
}

// SaveView is a list's Save view menu: the list's canonical query the form
// posts (board.Filter.Query, with the project's id on a project's list),
// the page's address (where a refused name is shown again), and a refused
// name with core's message.
type SaveView struct {
	Show        bool
	Query, From string
	Name, Error string
}

// ProjectChoice is a project in the Projects menu.
type ProjectChoice struct{ ID, Key string }

// MenuOption is one choice in a filter menu: the filter value and its words.
type MenuOption struct{ Value, Label string }

// MenuItem is one link in a filter menu. Meta is a muted second line and
// Bar a thin progress bar of Done of Total under it: the Milestone menu's
// items (VAQ-372).
type MenuItem struct {
	Label, Href string
	On          bool
	Meta        string
	Bar         bool
	Done, Total int64
}

// Href is the page's address with f: the view's always with a query.
func (b FilterBar) Href(f board.Filter) string { return b.href(f) }

func (b FilterBar) href(f board.Filter) string {
	if b.InView {
		return b.Base + "?" + f.Query().Encode()
	}
	return FilterHref(b.Base, f)
}

// listHref is a Projects menu link: /list with f, or the view with f.
func (b FilterBar) listHref(f board.Filter) string {
	if b.InView {
		return b.href(f)
	}
	return FilterHref("/list", f)
}

// clearHref is Clear filters: the bare page, or on a view its projects
// alone (the bare view is the stored query).
func (b FilterBar) clearHref() string {
	if b.InView {
		return b.href(board.Filter{Priority: -1}.WithProjects(b.Filter.Projects))
	}
	return b.Base
}

// MissingTag is the tag filter's name when no tag of the project matches
// it (in any case or normalisation), such as a saved link from before a
// rename; "" when there is no tag filter or one matches.
func (b FilterBar) MissingTag() string {
	if b.Filter.Tag == "" || slices.ContainsFunc(b.Tags, func(t string) bool { return core.SameTag(t, b.Filter.Tag) }) {
		return ""
	}
	return b.Filter.Tag
}

// clearTag is the page without the tag filter, keeping the others.
func (b FilterBar) clearTag() string { return b.href(b.Filter.With("tag", "")) }

// toggle is a quick chip: a link to the filter with key switched.
func (b FilterBar) toggle(label, key string, on bool) Chip {
	next := b.Filter.With(key, "1")
	if on {
		next = b.Filter.With(key, "")
	}
	return Chip{Label: label, Href: b.href(next), On: on}
}

// item is a menu link setting key to value, or clearing it when it is
// already the value.
func (b FilterBar) item(label, key, value string, on bool) MenuItem {
	next := b.Filter.With(key, value)
	if on {
		next = b.Filter.With(key, "")
	}
	return MenuItem{Label: label, Href: b.href(next), On: on}
}

func (b FilterBar) priorityItems() []MenuItem {
	var out []MenuItem
	for p := int64(1); p <= 4; p++ {
		out = append(out, b.item(PriorityLabel(p), "priority", strconv.FormatInt(p, 10), b.Filter.Priority == p))
	}
	return append(out, b.item(PriorityLabel(0), "priority", "0", b.Filter.Priority == 0))
}

// milestoneItems are the Milestone menu's: each milestone with its due
// day, "3 of 8 done" and a bar, then "No milestone · N open".
func (b FilterBar) milestoneItems() []MenuItem {
	var out []MenuItem
	for _, m := range b.Milestones {
		i := b.item(m.Name, "milestone", m.ID, b.Filter.Milestone == m.ID)
		i.Meta = milestoneMeta(m)
		i.Bar, i.Done, i.Total = true, m.Done, m.Total
		out = append(out, i)
	}
	none := "No milestone"
	if b.NoMilestone >= 0 {
		none += " · " + strconv.FormatInt(b.NoMilestone, 10) + " open"
	}
	return append(out, b.item(none, "milestone", "none", b.Filter.Milestone == "none"))
}

// milestoneMeta is a milestone's due day, if it has one, and its progress:
// "Dec 15, 2026 · 3 of 8 done".
func milestoneMeta(m board.MilestoneProgress) string {
	done := strconv.FormatInt(m.Done, 10) + " of " + strconv.FormatInt(m.Total, 10) + " done"
	if m.Due == "" {
		return done
	}
	return m.Due + " · " + done
}

// milestoneName names the milestone filter: "No milestone", the
// milestone's name, "Unknown" for an id the menu lacks, or "" unfiltered.
func (b FilterBar) milestoneName() string {
	switch b.Filter.Milestone {
	case "":
		return ""
	case "none":
		return "No milestone"
	}
	for _, m := range b.Milestones {
		if m.ID == b.Filter.Milestone {
			return m.Name
		}
	}
	return "Unknown"
}

// milestoneLabel is the Milestone menu's button: "Milestone", or
// "Milestone: Beta" when one is chosen, as Group and Sort name theirs.
func (b FilterBar) milestoneLabel() string {
	if n := b.milestoneName(); n != "" {
		return "Milestone: " + n
	}
	return "Milestone"
}

// tagItems lists the project's tags, keeping the active one even when no
// ticket carries it (in any case or normalisation).
func (b FilterBar) tagItems() []MenuItem {
	var out []MenuItem
	found := false
	for _, t := range b.Tags {
		on := b.Filter.Tag != "" && core.SameTag(t, b.Filter.Tag)
		found = found || on
		out = append(out, b.item(t, "tag", t, on))
	}
	if b.Filter.Tag != "" && !found {
		out = append(out, b.item(b.Filter.Tag, "tag", b.Filter.Tag, true))
	}
	return out
}

func (b FilterBar) categoryItems() []MenuItem {
	var out []MenuItem
	for _, c := range core.Categories {
		out = append(out, b.item(CategoryLabel(c), "category", c, b.Filter.Category == c))
	}
	return out
}

// active is a removable chip per filter in force beyond Mine and Agents:
// each links to the filter without it.
func (b FilterBar) active() []Chip {
	f := b.Filter
	var out []Chip
	add := func(label, key string) {
		out = append(out, Chip{Label: label, Href: b.href(f.With(key, "")), On: true})
	}
	if f.Priority >= 0 {
		add("Priority: "+PriorityLabel(f.Priority), "priority")
	}
	if f.Milestone != "" {
		add("Milestone: "+b.milestoneName(), "milestone")
	}
	if f.Tag != "" {
		label := f.Tag
		for _, t := range b.Tags {
			if core.SameTag(t, f.Tag) {
				label = t
			}
		}
		add("Tag: "+label, "tag")
	}
	if f.Category != "" && b.Categories {
		add("Status: "+CategoryLabel(f.Category), "category")
	}
	if f.Status != "" && b.Categories {
		add("Status: "+b.StatusName, "status")
	}
	if f.Assignee != "" {
		label := "Assignee"
		if b.AssigneeName != "" {
			label += ": " + b.AssigneeName
		}
		add(label, "assignee")
	}
	return out
}

// menuOn says whether a menu's filter is in force, so its button reads as on.
func menuOn(items []MenuItem) bool {
	for _, i := range items {
		if i.On {
			return true
		}
	}
	return false
}

// menuButtonClass is a menu's summary, drawn like a chip.
func menuButtonClass(on bool) string {
	return chipClass(on) + " inline-flex cursor-pointer list-none items-center gap-1 [&::-webkit-details-marker]:hidden"
}

func lower(s string) string { return strings.ToLower(s) }

func menuItemClass(on bool) string {
	base := "block rounded px-2 py-1 text-sm hover:bg-paper-alt hover:text-accent focus-visible:outline-2 focus-visible:outline-accent "
	if on {
		return base + "font-semibold text-accent"
	}
	return base + "text-ink"
}

// Group and sort fields as the menus word them (AB-R5); the first of each
// is the default.
var groupFields = []MenuOption{
	{"", "Status"}, {board.ByPriority, "Priority"}, {board.ByAssignee, "Assignee"}, {board.ByMilestone, "Milestone"},
}

var sortFields = []MenuOption{
	{"", "Board order"}, {board.ByPriority, "Priority"}, {board.ByStatus, "Status"}, {board.ByAssignee, "Assignee"}, {board.ByMilestone, "Milestone"},
}

func fieldName(fields []MenuOption, v string) string {
	for _, o := range fields {
		if o.Value == v {
			return o.Label
		}
	}
	return fields[0].Label
}

func (b FilterBar) groupName() string { return fieldName(groupFields, b.Filter.By) }
func (b FilterBar) sortName() string  { return fieldName(sortFields, b.Filter.Sort) }

func (b FilterBar) fieldItems(fields []MenuOption, key, current string) []MenuItem {
	out := make([]MenuItem, len(fields))
	for i, o := range fields {
		out[i] = MenuItem{Label: o.Label, Href: b.href(b.Filter.With(key, o.Value)), On: o.Value == current}
	}
	return out
}

// groupItems and sortItems are the Group and Sort menus' choices; the
// current one is marked, and the default clears its key.
func (b FilterBar) groupItems() []MenuItem { return b.fieldItems(groupFields, "by", b.Filter.By) }
func (b FilterBar) sortItems() []MenuItem  { return b.fieldItems(sortFields, "sort", b.Filter.Sort) }

// showProjects says whether the Projects menu is drawn: on a list, with
// more than one project to choose from.
func (b FilterBar) showProjects() bool { return b.Arrange && len(b.ProjectChoices) > 1 }

// coveredProjects is the set of project ids the list covers: the page's
// project, the filter's, else every project offered (not archived).
func (b FilterBar) coveredProjects() []string {
	switch {
	case b.CurrentProject != "":
		return []string{b.CurrentProject}
	case len(b.Filter.Projects) > 0:
		return b.Filter.Projects
	}
	ids := make([]string, len(b.ProjectChoices))
	for i, c := range b.ProjectChoices {
		ids[i] = c.ID
	}
	return ids
}

// projectsSummary is the Projects menu's button: "Projects: VAQ",
// "Projects: OTH, VAQ" or "Projects: All" (a list across every project not
// archived).
func (b FilterBar) projectsSummary() string {
	if b.CurrentProject == "" && len(b.Filter.Projects) == 0 {
		return "Projects: All"
	}
	var keys []string
	for _, id := range b.coveredProjects() {
		if i := slices.IndexFunc(b.ProjectChoices, func(c ProjectChoice) bool { return c.ID == id }); i >= 0 {
			keys = append(keys, b.ProjectChoices[i].Key)
		}
	}
	slices.Sort(keys)
	return "Projects: " + strings.Join(keys, ", ")
}

// projectItems are "All projects" and one item per project. Each links to
// /list (or the view) with the project toggled in or out of the covered set, the status
// and milestone filters dropped (they are one project's); the last project
// can't be toggled out.
func (b FilterBar) projectItems() []MenuItem {
	base := b.Filter.ForSpanning()
	covered := b.coveredProjects()
	implicit := b.CurrentProject == "" && len(b.Filter.Projects) == 0
	out := []MenuItem{{Label: "All projects", Href: b.listHref(base.WithProjects(nil)), On: implicit}}
	for _, c := range b.ProjectChoices {
		in := slices.Contains(covered, c.ID)
		next := append(slices.Clone(covered), c.ID)
		if in {
			next = slices.DeleteFunc(slices.Clone(covered), func(id string) bool { return id == c.ID })
		}
		href := b.href(b.Filter)
		if len(next) > 0 {
			href = b.listHref(base.WithProjects(next))
		}
		out = append(out, MenuItem{Label: c.Key, Href: href, On: in && !implicit})
	}
	return out
}

// projectWords is where a missing tag is missing from.
func (b FilterBar) projectWords() string {
	if b.Spanning {
		return "these projects"
	}
	return "this project"
}
