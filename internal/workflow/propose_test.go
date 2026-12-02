package workflow

import "testing"

// VAQ-349: a proposal always reads without a problem, keeps the values it
// was given when they're valid, and falls back to the template's examples
// (a gate to NoGate) when one isn't.
func TestProposeSettings(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Proposal
		want Settings
	}{
		{"empty", Proposal{}, Settings{Gate: NoGate, TicketBranch: DefaultTicketBranch, EpicBranch: DefaultEpicBranch, CommitSubject: DefaultSubject}},
		{"found", Proposal{Gate: "make vet lint test", TicketBranch: "feature/{key}-{number}-{slug}", EpicBranch: "feature/{run}", Subject: "{summary} ({ticket})"},
			Settings{Gate: "make vet lint test", TicketBranch: "feature/{key}-{number}-{slug}", EpicBranch: "feature/{run}", CommitSubject: "{summary} ({ticket})"}},
		{"refused", Proposal{Gate: "a\nb", TicketBranch: "x..y/{number}", EpicBranch: "{run}", Subject: "{nope} ({ticket})"},
			Settings{Gate: NoGate, TicketBranch: DefaultTicketBranch, EpicBranch: DefaultEpicBranch, CommitSubject: DefaultSubject}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := ProposeSettings(tc.in)
			s, problems := ParseSettings(src)
			if len(problems) != 0 {
				t.Fatalf("%+v\n%s", problems, src)
			}
			if s.Gate != tc.want.Gate || s.TicketBranch != tc.want.TicketBranch || s.EpicBranch != tc.want.EpicBranch || s.CommitSubject != tc.want.CommitSubject {
				t.Fatalf("%+v\n%s", s, src)
			}
			if s.Merge != "merge" || len(s.HardStops) != 1 || len(s.Audits) != 4 {
				t.Fatalf("%+v", s)
			}
			if (s.Gate == NoGate) != (s.GateNotes != "") {
				t.Fatalf("notes %q for gate %q", s.GateNotes, s.Gate)
			}
		})
	}
}
