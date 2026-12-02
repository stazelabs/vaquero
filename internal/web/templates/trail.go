package templates

// trailEmpty is the trail's empty state, for the kind shown.
func trailEmpty(kind string) string {
	switch kind {
	case "decided":
		return "Nothing decided yet."
	case "called":
		return "No calls yet."
	case "assumed":
		return "No assumptions wait to be confirmed."
	}
	return "Nothing on the trail yet. Decisions, calls, assumptions and revisions of the brief are listed here."
}
