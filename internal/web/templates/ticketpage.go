package templates

import (
	"net/url"
	"strconv"

	"github.com/a-h/templ"

	"github.com/stazelabs/vaquero/internal/board"
)

// The ticket page's parts (VAQ-173): the field bar's labels and chips, and
// the tabs.
const (
	fieldLabel = "mb-0.5 text-xs font-semibold uppercase tracking-wider text-muted"
	// fieldChip is a field's 24 px chip; the caller adds its border colour
	// and text.
	fieldChip = "inline-flex h-chip max-w-full min-w-0 items-center gap-1.5 rounded-sm border px-2 text-xs whitespace-nowrap"
	// tablistClass is shown only once app.js has made the panels tabs
	// (data-tabbed on the group); without it every panel shows, stacked.
	tablistClass  = "hidden overflow-x-auto border-b border-line group-data-[tabbed]/tabs:flex"
	tabPanelClass = "mt-4 group-data-[tabbed]/tabs:mt-3"
)

// count is a tab's count, "" for none.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// planCount is the Plan tab's "· rev 2", "" without a plan.
func planCount(p *PlanView) string {
	if p == nil {
		return ""
	}
	return "· rev " + strconv.FormatInt(p.Revision, 10)
}

// planTitle is the Plan panel's heading without the tabs.
func planTitle(p *PlanView) string {
	if p == nil {
		return "Plan"
	}
	return "Plan · rev " + strconv.FormatInt(p.Revision, 10)
}

// typed is what was typed in the box name before a refusal, else def.
func typed(v TicketView, name, def string) string {
	if s, ok := v.Typed[name]; ok {
		return s
	}
	return def
}

// titleDraft is the text of a title save refused as stale, kept as a draft
// in the open box (VAQ-253), or "" when there is none (no stale save, an
// error on the box, or the text is the title now). The box's value stays
// the title and the draft rides in data-draft, which app.js puts in on
// settle: the box then counts as edited, and Escape puts back the title.
func titleDraft(v TicketView) string {
	if v.Edit != "title" || v.FieldErr["title"] != "" {
		return ""
	}
	if d := typed(v, "title", v.Ticket.Title); d != v.Ticket.Title {
		return d
	}
	return ""
}

// typedOr is a type-ahead box's value: what was typed, else the parent's
// key for the parent box; the tag box starts empty.
func typedOr(v TicketView, name string) string {
	return typed(v, name, typeAheadCurrent(v, name))
}

// typeAheadCurrent is the box's value with nothing typed: the parent's key, or
// "" for tags. app.js puts it back when the menu closes (VAQ-255).
func typeAheadCurrent(v TicketView, name string) string {
	if name == "parent" && v.Parent != nil {
		return v.Parent.Key
	}
	return ""
}

// hookAttrs is the bare attribute that names a form for app.js.
func hookAttrs(hook string) templ.Attributes {
	if hook == "" {
		return nil
	}
	return templ.Attributes{hook: true}
}

// planEditLabel is the plan button's words.
func planEditLabel(p *PlanView) string {
	if p == nil {
		return "Write a plan"
	}
	return "Edit plan"
}

// planBase is the revision the editor was opened at, as the form sends it.
func planBase(p *PlanView) string {
	if p == nil {
		return "0"
	}
	return strconv.FormatInt(p.Revision, 10)
}

// planRaw is the plan's Markdown, "" without one.
func planRaw(p *PlanView) string {
	if p == nil {
		return ""
	}
	return p.Raw
}

// refTyped is what was typed in a reference box before a refusal, else def.
func refTyped(v TicketView, name, def string) string {
	if s, ok := v.RefTyped[name]; ok {
		return s
	}
	return def
}

func refKindOptions() []Option {
	return []Option{{"requirement", "Requirement"}, {"design", "Design"}, {"plan", "Plan"}, {"spec", "Spec"}, {"other", "Other"}}
}

// refTargetNote is the line under the Target box.
func refTargetNote(repoPath string) string {
	if repoPath == "" {
		return "Only URLs are taken until this project's repository is set."
	}
	return "A path in the repository, or a URL."
}

// headOOB is what #ticket-head's live refresh also swaps from the page it
// reads (ruling V-R37): the tab counts, the Work log and its newest-entry
// line, References and Links. They ride on the head's one request (V-R13),
// and the busy rule holds the head while any of them is in use (app.js).
const headOOB = "#tab-plan-n,#plan-heading,#tab-references-n,#tab-links-n,#tab-comments-n,#tab-work-log-n,#tab-history-n,#latest-work,#work-log-part,#ref-part,#links-part"

// listHref is the project's list filtered to one value of a field (AA-R8):
// status (an id), assignee (an actor id), milestone (an id) or tag (a
// name). An empty value, an unset field, has none.
func listHref(v TicketView, key, value string) string {
	if value == "" {
		return ""
	}
	return FilterHref("/p/"+v.Project.Key+"/list", board.ParseFilter(url.Values{}).With(key, value))
}
