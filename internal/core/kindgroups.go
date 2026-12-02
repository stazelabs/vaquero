package core

import "strings"

// KindGroup is a named set of event kinds: what Activity's kind filter,
// the API, the CLI and MCP take (ruling X-R12).
type KindGroup struct {
	Slug, Name string
	Kinds      []string
}

// kindGroupSpecs lists each group's kinds by exact name or "prefix.*", in
// the order the groups are shown. Every kind of EventKinds is in exactly
// one (TestEveryKindInAGroup).
var kindGroupSpecs = []struct {
	slug, name string
	kinds      []string
}{
	{"tickets", "Tickets", []string{EvTicketCreated, EvTicketUpdated, EvTicketMoved, EvCriterionUpdated}},
	{"comments", "Comments", []string{"comment.*"}},
	{"work-log", "Work log", []string{EvWorkLogged}},
	{"attachments", "Attachments", []string{"attachment.*"}},
	{"links", "Links and references", []string{"link.*", EvProjectLinked, EvProjectUnlinked, "ref.*"}},
	{"claims", "Claims", []string{EvTicketClaimed, EvTicketReleased, EvClaimLapsed}},
	{"decisions", "Briefs, plans and decisions", []string{"brief.*", "plan.*", "decision.*"}},
	{"runs", "Runs and audits", []string{"run.*", "audit.*"}},
	{"sessions", "Sessions", []string{"session.*"}},
	{"settings", "Project settings", []string{EvProjectCreated, EvProjectUpdated, EvProjectArchived, EvProjectRestored, EvProjectDeleted, "status.*", "milestone.*", "tag.*"}},
	{"access", "Access", []string{"actor.*", "token.*", "view.*", "owner.*"}},
	{"reorders", "Reorders", []string{EvTicketReordered}},
}

// KindGroups returns the groups in X-R12's order, each with its kinds in
// EventKinds' order. The slices are fresh copies.
func KindGroups() []KindGroup {
	all := EventKinds()
	out := make([]KindGroup, 0, len(kindGroupSpecs))
	for _, s := range kindGroupSpecs {
		g := KindGroup{Slug: s.slug, Name: s.name}
		for _, k := range all {
			for _, m := range s.kinds {
				if m == k || (strings.HasSuffix(m, ".*") && strings.HasPrefix(k, m[:len(m)-1])) {
					g.Kinds = append(g.Kinds, k)
					break
				}
			}
		}
		out = append(out, g)
	}
	return out
}

// KindGroupFor finds a group by its slug. (The brief's name, KindGroup,
// is the type's.)
func KindGroupFor(slug string) (KindGroup, bool) {
	for _, g := range KindGroups() {
		if g.Slug == slug {
			return g, true
		}
	}
	return KindGroup{}, false
}
