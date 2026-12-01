package core_test

import (
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

// X-R12: every event kind is in exactly one group, run W's kinds in Runs
// and run V's work.logged in Work log.
func TestEveryKindInAGroup(t *testing.T) {
	seen := map[string]string{}
	for _, g := range core.KindGroups() {
		if g.Slug == "" || g.Name == "" || len(g.Kinds) == 0 {
			t.Errorf("group %+v is incomplete", g)
		}
		for _, k := range g.Kinds {
			if prev, dup := seen[k]; dup {
				t.Errorf("%s is in %s and %s", k, prev, g.Slug)
			}
			seen[k] = g.Slug
		}
	}
	for _, k := range core.EventKinds() {
		if seen[k] == "" {
			t.Errorf("%s is in no group", k)
		}
		delete(seen, k)
	}
	for k := range seen {
		t.Errorf("group names %s, which is no event kind", k)
	}
	for k, want := range map[string]string{
		core.EvRunMerged: "runs", core.EvRunCreated: "runs", core.EvAuditRecorded: "runs", core.EvWorkLogged: "work-log",
		core.EvTicketReordered: "reorders", core.EvClaimLapsed: "claims", core.EvTagRenamed: "settings",
		core.EvProjectLinked: "links", core.EvRefAdded: "links", core.EvPlanRevised: "decisions",
		core.EvTokenCreated: "access", core.EvViewUpdated: "access", core.EvSessionLapsed: "sessions", core.EvTicketMoved: "tickets", core.EvCriterionUpdated: "tickets",
	} {
		if g, _ := core.KindGroupFor(want); !slices.Contains(g.Kinds, k) {
			t.Errorf("%s isn't in %s", k, want)
		}
	}
	if g, _ := core.KindGroupFor("runs"); g.Name != "Runs and audits" {
		t.Errorf("runs group is %q", g.Name)
	}
	slugs := []string{}
	for _, g := range core.KindGroups() {
		slugs = append(slugs, g.Slug)
	}
	want := []string{"tickets", "comments", "work-log", "attachments", "links", "claims", "decisions", "runs", "sessions", "settings", "access", "reorders"}
	if !slices.Equal(slugs, want) {
		t.Errorf("order %v, want %v", slugs, want)
	}
	if _, ok := core.KindGroupFor("bogus"); ok {
		t.Error("bogus is a group")
	}
}
