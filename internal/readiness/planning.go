package readiness

import "strings"

// PlanningWork says whether a readiness answer is work for a planner: the
// plan is missing or went stale. "Can't check its files" and an approval on
// hold are not, whatever their action says (VAQ-222, ruling 8). The
// needs-a-plan queue and the ticket's Work this line share it (VAQ-232).
func PlanningWork(r Readiness) bool {
	if r.Ready || len(r.Reasons) != 1 {
		return false
	}
	reason := r.Reasons[0]
	return reason == AskForApproval ||
		strings.HasPrefix(reason, "Changed since approval: ") ||
		strings.HasPrefix(reason, "Its epic changed since approval: ")
}

// PlanTarget is the ticket to plan for a ticket keyed key whose readiness
// is r: the epic its readiness names, else the ticket itself.
func PlanTarget(r Readiness, key string) string {
	if r.Epic != "" {
		return r.Epic
	}
	return key
}
