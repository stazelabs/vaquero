package workflow

import "strings"

// Proposal is what `vaquero connect` found in a repository to propose its
// workflow settings from (VAQ-349): the gate command, "" when it found
// none, and the branch patterns and commit subject, "" for the template's
// examples. The rest (merge, hard stops, audits) is the template's
// examples as they stand.
type Proposal struct {
	Gate, TicketBranch, EpicBranch, Subject string
}

// The template's examples, which a proposal falls back to.
const (
	DefaultTicketBranch = "{key}-{number}-{slug}"
	DefaultEpicBranch   = "{run}"
	DefaultSubject      = "{Area}: {summary} ({ticket})"
	// NoGate is the gate proposed when none was found: it fails, saying
	// why, until it is replaced, so a run never passes a gate nobody set.
	NoGate = `echo "No gate yet: put the command that must pass in .vaquero/workflow.md" >&2 && false`
)

// ProposeSettings is p as a settings file that ParseSettings reads without
// a problem. A value it would refuse is replaced by the template's example
// (a gate by NoGate), so whatever connect writes passes
// `vaquero workflow settings --check`.
func ProposeSettings(p Proposal) string {
	if p.TicketBranch == "" {
		p.TicketBranch = DefaultTicketBranch
	}
	if p.EpicBranch == "" {
		p.EpicBranch = DefaultEpicBranch
	}
	if p.Subject == "" {
		p.Subject = DefaultSubject
	}
	if p.Gate == "" {
		p.Gate = NoGate
	}
	src := renderProposal(p)
	_, problems := ParseSettings(src)
	if len(problems) == 0 {
		return src
	}
	for _, pr := range problems {
		switch pr.Section {
		case "Gate":
			p.Gate = NoGate
		case "Branches":
			p.TicketBranch, p.EpicBranch = DefaultTicketBranch, DefaultEpicBranch
		case "Commits":
			p.Subject = DefaultSubject
		}
	}
	return renderProposal(p)
}

func renderProposal(p Proposal) string {
	var b strings.Builder
	b.WriteString("# Workflow settings\n\n")
	b.WriteString("Proposed by `vaquero connect` from this repository. Check each section, change what doesn't fit, and commit the file to main, where the workflow prompts read it. `vaquero workflow settings` prints the template, which explains each section.\n\n")
	b.WriteString("## Gate\n\n```\n" + p.Gate + "\n```\n\n")
	if p.Gate == NoGate {
		b.WriteString("No test command was found in this repository, so this gate fails until you put the command that must pass in its place.\n\n")
	}
	b.WriteString("## Branches\n\n- Ticket: `" + p.TicketBranch + "`\n- Epic: `" + p.EpicBranch + "`\n\n")
	b.WriteString("## Commits\n\n- Subject: `" + p.Subject + "`\n\n")
	b.WriteString("## Merge\n\nmerge\n\n")
	b.WriteString("## Hard stops\n\n- Pushing to the remote, creating a tag or cutting a release.\n\n")
	b.WriteString("## Audits\n\n| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 | 7 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |\n| docs | 5 | 14 |\n")
	return b.String()
}
