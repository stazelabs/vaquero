package templates

import "strconv"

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
