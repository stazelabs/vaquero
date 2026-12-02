package templates

import (
	"html/template"
	"net/url"
	"strconv"
	"strings"
)

// DecisionCardView is one decision as a card the owner answers in place:
// the inbox's Decide and Rulings, and the ticket page (VAQ-172).
type DecisionCardView struct {
	ID         string
	Kind       string // question, approval or ruling
	Subject    string // an approval's: plan, merge or release
	ProjectKey string
	AskedBy    string
	Age        string
	Question   template.HTML // rendered Markdown
	// Options in the order shown: the recommended one first.
	Options []CardOption
	// Covers is what approving a plan approval covers, as asked; PlanKey
	// the ticket whose plan Show plan opens ("" for none).
	Covers, PlanKey string
	// RunLine is a merge approval's run and its pinned head, "run-w · at
	// 1a2b3c4", linking RunHref (W-R21); "" for any other decision.
	RunLine, RunHref string
	// Criteria are a merge approval's lines for its run's tickets with
	// acceptance criteria open, "VAQ-12: 2 of 5 acceptance criteria aren't
	// met." (VAQ-331); none when every one is met or waived.
	Criteria []CriteriaLine
	Tickets  []TicketRef
	// Error is core's refusal of the last answer, shown under the buttons.
	Error string
	// Answered says how an answered decision was answered, or a ruling's
	// call ("claude ruled Left").
	Answered string
	// Back is where the card's forms return without JavaScript.
	Back string
	// Note is the note sent with a refused answer, kept in its box.
	Note string
	// Pair says some option moves something on (VAQ-222): its form then
	// says so with pair=1, and each such option (CardOption.Step) has a
	// hold button beside it. StepLabel is where a text answer's move-on
	// goes ("move to Todo"), "" when it has no pair.
	Pair      bool
	StepLabel string
	// Held is an answered decision on hold: the card is short, its answer
	// (Answer, HeldAgo) and Go, which takes GoLabel's step ("" for a Go
	// with nothing to name).
	Held            bool
	Answer, HeldAgo string
	GoLabel         string
	// Assumed is an open assumption (VAQ-345): its card offers Confirm,
	// and Change with written text, in place of options.
	Assumed bool
}

// CardOption is one option's button and the trade-off under it. Step is
// where choosing it moves on ("move to Todo", "build it"), "" when the
// option has no pair: one button, as before.
type CardOption struct {
	Label, Tradeoff string
	Recommended     bool
	Step            string
}

// InboxChip is one filter chip along the inbox's top.
type InboxChip struct {
	Label, Href string
	On          bool
}

// InboxReviewRow is a ticket waiting in review.
type InboxReviewRow struct {
	Key, Title, MovedBy, Age string
	Priority                 int64
}

// InboxLapse is a claim that lapsed lately; Seq is its event, which
// app.js's Dismiss records.
type InboxLapse struct {
	Seq                    int64
	Agent, Key, Title, Ago string
}

// InboxRuling is a ruling an agent made, folded to two lines (VAQ-370):
// its question, then the project, the call, the agent and how long ago.
type InboxRuling struct {
	Card     DecisionCardView
	Question string
	Ruled    string
	// ProjectKey, Agent and Ago are the second line's: the ruling's
	// project, the agent that made it and when.
	ProjectKey, Agent, Ago string
}

// InboxAnswered is a decision answered today, with how.
type InboxAnswered struct {
	ID, ProjectKey, Question, Answer, How, Ago string
}

// InboxView is /inbox.
type InboxView struct {
	Self     string // the page's address with its filters, for live refreshes
	Chips    []InboxChip
	Decide   []DecisionCardView
	Held     []DecisionCardView // On hold (VAQ-222): answered and held, oldest first
	Review   []InboxReviewRow
	Check    []InboxLapse
	Rulings  []InboxRuling
	Answered []InboxAnswered
}

// empty reports whether nothing waits on the owner.
func (v InboxView) empty() bool {
	return len(v.Decide)+len(v.Held)+len(v.Review)+len(v.Check)+len(v.Rulings) == 0
}

// kindLabel is a card's kind as its head line names it.
func kindLabel(c DecisionCardView) string {
	if c.Assumed {
		return "Assumption"
	}
	switch c.Kind {
	case "approval":
		switch c.Subject {
		case "plan":
			return "Plan approval"
		case "merge":
			return "Merge approval"
		case "release":
			return "Release approval"
		}
		return "Approval"
	case "ruling":
		return "Ruling"
	}
	return "Question"
}

// withdrawQuestion is the confirm dialog's question for a card's Withdraw.
func withdrawQuestion(c DecisionCardView) string {
	if c.Kind == "approval" {
		return "Withdraw this approval? It can be asked again."
	}
	return "Withdraw this question? It can be asked again."
}

// openTicketAfter is the ticket an inbox card's refusal links to: a plan
// approval refused as stale ("…; ask again.") is asked again from its
// ticket's page. On that page (Back is the ticket) the readiness block's
// Ask again is beside the card, so "" there.
func openTicketAfter(c DecisionCardView) string {
	if c.PlanKey == "" || !strings.HasSuffix(c.Error, "; ask again.") || strings.HasPrefix(c.Back, "/t/") {
		return ""
	}
	return c.PlanKey
}

func cardAnswerURL(id string) string   { return "/inbox/" + url.PathEscape(id) + "/answer" }
func cardWithdrawURL(id string) string { return "/inbox/" + url.PathEscape(id) + "/withdraw" }
func cardGoURL(id string) string       { return "/inbox/" + url.PathEscape(id) + "/go" }

// moveOnText is an option's move-on button: "Red, move to Todo", or the
// label alone without a pair.
func moveOnText(label, step string) string {
	if step == "" {
		return label
	}
	return label + ", " + step
}

// heldLine is a held card's answer line: "Blue · Answered directly by you
// · Held 2 hours ago", leaving out what a refused Go's card lacks.
func heldLine(c DecisionCardView) string {
	var parts []string
	for _, p := range []string{c.Answer, c.Answered, c.HeldAgo} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

// goText is a held card's Go: "Go: build it", or "Go".
func goText(step string) string {
	if step == "" {
		return "Go"
	}
	return "Go: " + step
}

// optionClass is an option's button: the recommended one filled, the rest
// outlined, so no option looks preferred unless the agent said so.
func optionClass(recommended bool) string {
	base := "inline-flex h-chip items-center gap-1.5 rounded-sm px-2 text-xs font-medium focus:outline-none focus-visible:ring-2 focus-visible:ring-accent/50 max-sm:h-10.5 max-sm:text-sm"
	if recommended {
		return base + " bg-accent text-paper hover:bg-accent/90"
	}
	return base + " border border-line bg-paper text-ink hover:border-accent"
}

// optionKey is an option's number for the 1 to 9 keys, "" past nine.
func optionKey(i int) string {
	if i >= 9 {
		return ""
	}
	return strconv.Itoa(i + 1)
}

func countText(n int) string { return strconv.Itoa(n) }
