package readiness

import "testing"

func TestPlanningWork(t *testing.T) {
	cases := []struct {
		name string
		r    Readiness
		want bool
	}{
		{"ask", Readiness{Reasons: []string{AskForApproval}, Action: ActionAsk}, true},
		{"changed", Readiness{Reasons: []string{Changed("its description")}, Action: ActionAskAgain}, true},
		{"epic changed", Readiness{Reasons: []string{EpicChanged("VAQ-1's description")}, Action: ActionAskAgain, Epic: "VAQ-1"}, true},
		{"unchecked", Readiness{Reasons: []string{Unchecked(WhyNoGit)}}, false},
		{"unchecked repo changed", Readiness{Reasons: []string{Unchecked(WhyRepoChanged)}, Action: ActionAskAgain}, false},
		{"on hold", Readiness{Reasons: []string{OnHold}}, false},
		{"ready", Readiness{Ready: true, Reasons: []string{}}, false},
		{"not a todo", Readiness{Reasons: []string{}}, false},
	}
	for _, c := range cases {
		if got := PlanningWork(c.r); got != c.want {
			t.Errorf("%s: PlanningWork = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPlanTarget(t *testing.T) {
	if got := PlanTarget(Readiness{Epic: "VAQ-1"}, "VAQ-2"); got != "VAQ-1" {
		t.Errorf("with an epic: %q", got)
	}
	if got := PlanTarget(Readiness{}, "VAQ-2"); got != "VAQ-2" {
		t.Errorf("without one: %q", got)
	}
}
