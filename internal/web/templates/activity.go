package templates

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/markdown"
)

// EventView is one activity line: who did what, and how long ago.
type EventView struct {
	Actor, Kind, ProjectKey, TicketKey, TicketTitle, Ago string
	Payload                                              map[string]any
	// Seq is the event's sequence number (the history's "Show changes"
	// reads its diff by it).
	Seq int64

	// Reader is the key of the ticket whose page shows the line, so a link
	// event reads from that ticket's side; "" on the activity feed.
	Reader string

	// ActorID tells actors apart when FoldReorders compares lines.
	ActorID string
	// Times is how many reorders a folded line stands for (0 or 1: one).
	Times int
	// Target is a link event's other ticket as it is now, looked up by
	// payload.to_id (ResolveTargets); unset, the recorded key is shown.
	Target LinkTarget

	// The feed row (Activity): When is the time as "Nov 26 14:03" in UTC
	// and Ago its title; Second is the time to the second; ActorKind is
	// "agent" or "human"; Meta is where the change came from as reported.
	When, Second string
	ActorKind    string
	// At is the instant, for the stream's fold; zero where a view doesn't
	// set it.
	At   time.Time
	Meta map[string]string
	// Entries lists the work log entries a folded line stands for, newest
	// first, as FoldWorkLog found them.
	Entries []FoldEntry

	// Links are the page's resolved names (VAQ-226, AA-R7): EventParts
	// links the ticket keys, project keys and decision ids in the
	// sentence and marks its git names. ActorHref is where the actor's
	// name links (Activity filtered by who), "" for no link.
	Links     markdown.Links
	ActorHref string
}

// FoldEntry is one event inside a folded line.
type FoldEntry struct {
	When, Second string
	Seq          int64
	// EntryID is the work log entry, First its first line (set by the
	// page's reader).
	EntryID, First string
}

// LinkTarget is a link event's other ticket, looked up by id when the
// history is shown. Known is false for an event with no to_id (or one not
// looked up); Key is "" when the ticket is gone.
type LinkTarget struct {
	Known bool
	Key   string
}

// TargetID is a link event's payload.to_id, "" for any other event.
func (e EventView) TargetID() string {
	if e.Kind != core.EvLinkCreated && e.Kind != core.EvLinkDeleted {
		return ""
	}
	id, _ := e.Payload["to_id"].(string)
	return id
}

// ResolveTargets sets Target on each link event from keys (ticket id to
// its current key; a missing id is a deleted ticket).
func ResolveTargets(evs []EventView, keys map[string]string) {
	for i := range evs {
		if id := evs[i].TargetID(); id != "" {
			evs[i].Target = LinkTarget{Known: true, Key: keys[id]}
		}
	}
}

// SentencePart is a piece of an event's sentence; Href links it to a ticket,
// project or decision (Title is the link's title). Git and Ref mark a git
// name the page looks up after it loads (AA-R4).
type SentencePart struct {
	Text, Href, Title, Git, Ref string
}

// EventParts is EventSentence in pieces, with the tickets a link event
// names linked (not "this ticket", a deleted ticket or a recorded key that
// may no longer lead anywhere). Other events are one unlinked piece.
func EventParts(e EventView) []SentencePart {
	parts := eventParts(e)
	if len(e.Links.Tickets)+len(e.Links.Projects)+len(e.Links.Decisions) == 0 && !e.Links.Git {
		return parts
	}
	var out []SentencePart
	for _, p := range parts {
		if p.Href != "" {
			out = append(out, p)
			continue
		}
		for _, x := range markdown.LinkText(p.Text, e.Links) {
			out = append(out, SentencePart{Text: x.Text, Href: x.Href, Title: x.Title, Git: x.Git, Ref: x.Ref})
		}
	}
	return out
}

// EventFound is the text of each unlinked part of the event's sentence,
// the places a page looks for names to resolve (EventParts links them).
func EventFound(e EventView) []string {
	e.Links = markdown.Links{}
	var out []string
	for _, p := range eventParts(e) {
		if p.Href == "" {
			out = append(out, p.Text)
		}
	}
	return out
}

func eventParts(e EventView) []SentencePart {
	if e.Kind != core.EvLinkCreated && e.Kind != core.EvLinkDeleted {
		return []SentencePart{{Text: EventSentence(e)}}
	}
	from := e.ticketPart(e.TicketKey, true)
	to := e.targetPart()
	if e.Kind == core.EvLinkDeleted {
		return []SentencePart{{Text: "removed a link from "}, from, {Text: " to "}, to}
	}
	kind, _ := e.Payload["kind"].(string)
	switch kind {
	case "blocks":
		return []SentencePart{{Text: "marked "}, from, {Text: " as blocking "}, to}
	case "duplicates":
		return []SentencePart{{Text: "marked "}, from, {Text: " as a duplicate of "}, to}
	}
	return []SentencePart{{Text: "related "}, from, {Text: " to "}, to}
}

// ticketPart names a ticket for the reader, linked when link is set and it
// isn't the reader's own ticket.
func (e EventView) ticketPart(key string, link bool) SentencePart {
	name := e.side(key)
	if !link || name != key || key == "" {
		return SentencePart{Text: name}
	}
	return SentencePart{Text: key, Href: "/t/" + key}
}

// targetPart names a link event's other ticket: its current key when it was
// looked up by id ("a deleted ticket" when gone), else the recorded key,
// unlinked.
func (e EventView) targetPart() SentencePart {
	if !e.Target.Known {
		to, _ := e.Payload["to"].(string)
		return e.ticketPart(to, false)
	}
	if e.Target.Key == "" {
		return SentencePart{Text: "a deleted ticket"}
	}
	return e.ticketPart(e.Target.Key, true)
}

// hasLinks reports whether any part of the sentence is linked.
func hasLinks(parts []SentencePart) bool {
	return slices.ContainsFunc(parts, func(p SentencePart) bool { return p.Href != "" })
}

// FoldReorders folds each run of consecutive ticket.reordered lines by the
// same actor, with no other line between them, into its newest line,
// counted in Times. Any other event, a status change included, ends a run.
func FoldReorders(evs []EventView) []EventView {
	var out []EventView
	for _, e := range evs {
		if n := len(out); n > 0 && e.Kind == core.EvTicketReordered {
			last := &out[n-1]
			if last.Kind == core.EvTicketReordered && last.ActorID == e.ActorID {
				last.Times = max(last.Times, 1) + 1
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// FoldWorkLog folds each run of consecutive work.logged lines by the same
// actor on the same ticket into its newest line, counted in Times, as
// FoldReorders does: "logged 5 entries on VAQ-1". Another actor's line,
// another ticket's or any other event ends a run.
func FoldWorkLog(evs []EventView) []EventView {
	var out []EventView
	for _, e := range evs {
		if n := len(out); n > 0 && e.Kind == core.EvWorkLogged {
			last := &out[n-1]
			if last.Kind == core.EvWorkLogged && last.ActorID == e.ActorID && last.TicketKey == e.TicketKey {
				if len(last.Entries) == 0 {
					last.Entries = []FoldEntry{{When: last.When, Second: last.Second, Seq: last.Seq, EntryID: last.entryID()}}
				}
				last.Entries = append(last.Entries, FoldEntry{When: e.When, Second: e.Second, Seq: e.Seq, EntryID: e.entryID()})
				last.Times = max(last.Times, 1) + 1
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// side is how a ticket is named for the reader: "this ticket" on its own page.
func (e EventView) side(key string) string {
	if e.Reader != "" && key == e.Reader {
		return "this ticket"
	}
	return key
}

// ParsePayload decodes an event's JSON payload; a bad one reads as empty.
func ParsePayload(raw string) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

// fieldWords names ticket fields in activity lines, in the order listed.
var fieldWords = [][2]string{
	{"title", "title"}, {"body", "description"}, {"status", "status"}, {"priority", "priority"},
	{"assignee", "assignee"}, {"parent", "parent"}, {"milestone", "milestone"}, {"tags", "tags"},
	{"tier", "tier"}, {"model", "model"},
}

// EventSentence is what happened, after the actor's name: "moved VAQ-4
// from Todo to In progress". An unknown kind reads "made a change".
func EventSentence(e EventView) string {
	s := func(k string) string { v, _ := e.Payload[k].(string); return v }
	switch e.Kind {
	case core.EvProjectCreated:
		return "created project " + e.ProjectKey
	case core.EvProjectUpdated:
		if from, to, ok := change(e.Payload, "key"); ok {
			return fmt.Sprintf("changed the key of %s to %s", from, to)
		}
		return projectUpdated(e)
	case core.EvProjectArchived:
		return "archived project " + e.ProjectKey
	case core.EvProjectRestored:
		return "restored project " + e.ProjectKey
	case core.EvProjectDeleted:
		return "deleted project " + s("key")
	case core.EvProjectLinked, core.EvProjectUnlinked:
		verb := "depends on"
		if s("kind") == "relates" {
			verb = "relates to"
		}
		said := e.ProjectKey + " " + verb + " " + s("to")
		if e.Kind == core.EvProjectUnlinked {
			return "removed the note that " + said
		}
		return "noted that " + said
	case core.EvStatusCreated:
		return fmt.Sprintf("added status %s to %s", s("name"), e.ProjectKey)
	case core.EvStatusUpdated:
		if from, to, ok := change(e.Payload, "name"); ok {
			return fmt.Sprintf("renamed status %s to %s", from, to)
		}
		return "renamed a status in " + e.ProjectKey
	case core.EvStatusMoved:
		return fmt.Sprintf("moved status %s in %s", s("name"), e.ProjectKey)
	case core.EvStatusDeleted:
		return fmt.Sprintf("deleted status %s from %s", s("name"), e.ProjectKey)
	case core.EvMilestoneCreated:
		return fmt.Sprintf("added milestone %s to %s", s("name"), e.ProjectKey)
	case core.EvMilestoneUpdated:
		return "updated milestone " + s("name")
	case core.EvMilestoneClosed:
		return "closed milestone " + s("name")
	case core.EvMilestoneReopened:
		return "reopened milestone " + s("name")
	case core.EvTicketCreated:
		// The title as created, not as it is now.
		title := s("title")
		if title == "" {
			title = e.TicketTitle
		}
		if files, _ := e.Payload["attachments"].([]any); len(files) > 0 {
			return "created " + e.TicketKey + " with " + countLabel(int64(len(files)), "file", "files")
		}
		return "created " + e.TicketKey + " " + title
	case core.EvTicketUpdated:
		return ticketUpdated(e)
	case core.EvTicketMoved:
		return movedSentence(e)
	case core.EvCriterionUpdated:
		return criterionSentence(e)
	case core.EvTicketReordered:
		if e.Times > 1 {
			return fmt.Sprintf("reordered %s in %s %d times", e.TicketKey, s("status"), e.Times)
		}
		return fmt.Sprintf("reordered %s in %s", e.TicketKey, s("status"))
	case core.EvCommentCreated:
		return "commented on " + e.TicketKey
	case core.EvWorkLogged:
		if e.Times > 1 {
			return fmt.Sprintf("logged %d entries on %s", e.Times, e.TicketKey)
		}
		return "logged work on " + e.TicketKey
	case core.EvCommentUpdated:
		return "edited a comment on " + e.TicketKey
	case core.EvCommentDeleted:
		return "deleted a comment on " + e.TicketKey
	case core.EvAttachmentAdded:
		return "attached " + s("name") + " to " + e.TicketKey
	case core.EvAttachmentDeleted:
		return "removed the attachment " + s("name") + " from " + e.TicketKey
	case core.EvLinkCreated, core.EvLinkDeleted:
		var b strings.Builder
		for _, p := range EventParts(e) {
			b.WriteString(p.Text)
		}
		return b.String()
	case core.EvRefAdded:
		return "added the " + s("kind") + " reference " + refTarget(e) + " to " + e.TicketKey
	case core.EvRefRemoved:
		return "removed the " + s("kind") + " reference " + refTarget(e) + " from " + e.TicketKey
	case core.EvSessionStarted:
		if b := s("branch"); b != "" {
			return fmt.Sprintf("started session %s on %s", s("name"), b)
		}
		return "started session " + s("name")
	case core.EvSessionEnded:
		return "ended session " + s("name")
	case core.EvSessionLapsed:
		return "let session " + s("name") + " lapse"
	case core.EvRunCreated:
		return "made run " + s("name")
	case core.EvRunUpdated:
		return "changed run " + s("name")
	case core.EvRunRemoved:
		return "removed run " + s("name")
	case core.EvRunMerged:
		moved, _ := e.Payload["moved"].([]any)
		return s("name") + " reached main; " + countLabel(int64(len(moved)), "ticket", "tickets") + " moved to Done"
	case core.EvAuditRecorded:
		kind := core.AuditKindLabel(s("kind"))
		if kind != "QA" {
			kind = strings.ToLower(kind)
		}
		ids, _ := e.Payload["ticket_ids"].([]any)
		filed := "no tickets"
		if len(ids) > 0 {
			filed = countLabel(int64(len(ids)), "ticket", "tickets")
		}
		return "recorded a " + kind + " audit: " + filed + " filed"
	case core.EvActorCreated:
		return "joined"
	case core.EvActorUpdated:
		return actorUpdated(e)
	case core.EvTokenCreated:
		return fmt.Sprintf("created API token %s (%s…)", s("name"), s("prefix"))
	case core.EvTokenRevoked:
		return fmt.Sprintf("revoked API token %s (%s…)", s("name"), s("prefix"))
	case core.EvViewCreated:
		return "saved the view " + s("name")
	case core.EvViewUpdated:
		return viewUpdated(e)
	case core.EvViewDeleted:
		return "deleted the view " + s("name")
	case core.EvOwnerPasswordSet:
		return "set the password"
	case core.EvTicketClaimed:
		if renewed, _ := e.Payload["renewed"].(bool); renewed {
			return "renewed the claim on " + e.TicketKey
		}
		return "claimed " + e.TicketKey
	case core.EvTicketReleased:
		return "unclaimed " + e.TicketKey
	case core.EvClaimLapsed:
		if st := s("status"); st != "" {
			return fmt.Sprintf("let the claim on %s lapse; it is back in %s", e.TicketKey, st)
		}
		return "let the claim on " + e.TicketKey + " lapse"
	case core.EvPlanCreated:
		return "wrote the plan for " + e.TicketKey
	case core.EvPlanRevised:
		if n, ok := e.Payload["revision"].(float64); ok {
			return fmt.Sprintf("revised the plan for %s (revision %d)", e.TicketKey, int64(n))
		}
		return "revised the plan for " + e.TicketKey
	case core.EvBriefCreated:
		return "wrote the brief for " + e.ProjectKey
	case core.EvBriefRevised:
		if n, ok := e.Payload["revision"].(float64); ok {
			return fmt.Sprintf("revised the brief for %s (revision %d)", e.ProjectKey, int64(n))
		}
		return "revised the brief for " + e.ProjectKey
	case core.EvDecisionAsked, core.EvDecisionRuled, core.EvDecisionAnswered, core.EvDecisionWithdrawn, core.EvDecisionResumed:
		return decisionSentence(e)
	// A tag event is a project's; on a ticket's history (Reader set) it
	// reads as what happened to that ticket's tag.
	case core.EvTagRenamed:
		if e.Reader != "" {
			return fmt.Sprintf("renamed tag %s → %s", s("from"), s("to"))
		}
		return fmt.Sprintf("renamed tag %s to %s in %s (%s)", s("from"), s("to"), e.ProjectKey, tagTickets(e.Payload))
	case core.EvTagMerged:
		if e.Reader != "" {
			return fmt.Sprintf("merged tag %s into %s", s("from"), s("to"))
		}
		return fmt.Sprintf("merged tag %s into %s in %s (%s)", s("from"), s("to"), e.ProjectKey, tagTickets(e.Payload))
	case core.EvTagDeleted:
		if e.Reader != "" {
			return "deleted tag " + s("name")
		}
		return fmt.Sprintf("deleted tag %s from %s (%s)", s("name"), e.ProjectKey, tagTickets(e.Payload))
	}
	return "made a change"
}

// decisionSentence words a decision.* event: what was asked, ruled,
// answered (approved, overruled, relayed, held, moving tickets on),
// withdrawn or resumed, and about what.
func decisionSentence(e EventView) string {
	s := func(k string) string { v, _ := e.Payload[k].(string); return v }
	scope := func(prep string) string {
		ids, _ := e.Payload["ticket_ids"].([]any)
		switch {
		case e.TicketKey != "":
			return prep + " " + e.TicketKey
		case len(ids) > 1:
			return prep + " " + countLabel(int64(len(ids)), "ticket", "tickets") + " in " + e.ProjectKey
		}
		return "in " + e.ProjectKey
	}
	noun := map[string]string{"plan": "the plan", "merge": "a merge", "release": "a release"}[s("subject")]
	if noun == "" {
		noun = "a change"
	}
	answer := ""
	if a := s("answer"); a != "" {
		answer = ": " + a
	}
	if e.Payload["relayed"] == true {
		answer += " (relayed by " + s("relayed_by") + ")"
	}
	relayed := ""
	if e.Payload["relayed"] == true {
		relayed = " (relayed by " + s("relayed_by") + ")"
	}
	// What the answer or a Go did next (VAQ-222): the tickets it moved on,
	// or the hold.
	next := ""
	if moved, _ := e.Payload["moved"].([]any); len(moved) > 0 {
		to, _ := moved[0].(map[string]any)["to_status"].(string)
		who := countLabel(int64(len(moved)), "ticket", "tickets")
		if len(moved) == 1 && e.TicketKey != "" {
			who = e.TicketKey
		}
		next = ", and moved " + who + " to " + to
	} else if e.Payload["held"] == true {
		next = ", and held it"
	}
	kind := s("kind")
	switch e.Kind {
	case core.EvDecisionResumed:
		if kind == core.DecisionApproval {
			return "resumed the approval of " + noun + " " + scope("for") + relayed + next
		}
		return "resumed a question " + scope("about") + relayed + next
	case core.EvDecisionAsked:
		if kind == core.DecisionApproval {
			return "asked to approve " + noun + " " + scope("for")
		}
		return "asked a question " + scope("about")
	case core.EvDecisionRuled:
		return "made a ruling " + scope("on") + answer
	case core.EvDecisionAnswered:
		switch {
		case kind == core.DecisionApproval && e.Payload["approved"] == true:
			return "approved " + noun + " " + scope("for") + strings.TrimPrefix(answer, ": "+s("answer")) + next
		case kind == core.DecisionApproval:
			return "answered the request to approve " + noun + " " + scope("for") + answer + next
		case kind == core.DecisionRuling:
			return "overruled a ruling " + scope("on") + answer
		}
		return "answered a question " + scope("about") + answer + next
	}
	if kind == core.DecisionApproval {
		return "withdrew the request to approve " + noun + " " + scope("for")
	}
	return "withdrew a question " + scope("about")
}

// movedSentence words a ticket.moved event, naming both projects: "moved
// VAQ-4 to OTH as OTH-2 with 2 sub-tickets; 1 open decision stays in VAQ".
func movedSentence(e EventView) string {
	s := func(k string) string { v, _ := e.Payload[k].(string); return v }
	out := fmt.Sprintf("moved %s to %s as %s", s("from"), s("to_project"), s("to"))
	if subs, _ := e.Payload["sub_tickets"].([]any); len(subs) > 0 {
		out += " with " + countLabel(int64(len(subs)), "sub-ticket", "sub-tickets")
	}
	if n, _ := e.Payload["open_decisions"].(float64); n > 0 {
		verb := " stays in "
		if n > 1 {
			verb = " stay in "
		}
		out += "; " + countLabel(int64(n), "open decision", "open decisions") + verb + s("from_project")
	}
	return out
}

// tagTickets is a tag event's ticket count: "1 ticket", "3 tickets".
func tagTickets(p map[string]any) string {
	n, _ := p["tickets"].(float64)
	return countLabel(int64(n), "ticket", "tickets")
}

func ticketUpdated(e EventView) string {
	changes, _ := e.Payload["changes"].(map[string]any)
	if len(changes) == 1 {
		if from, to, ok := change(e.Payload, "status"); ok {
			return fmt.Sprintf("moved %s from %s to %s", e.TicketKey, from, to)
		}
	}
	var names []string
	for _, f := range fieldWords {
		if _, ok := changes[f[0]]; ok {
			names = append(names, f[1])
		}
	}
	if len(names) == 0 {
		return "updated " + e.TicketKey
	}
	return fmt.Sprintf("changed the %s of %s", joinAnd(names), e.TicketKey)
}

// criterionSentence is a criterion.updated sentence (VAQ-331): "marked
// VAQ-12 AC-3 met", "waived VAQ-12 AC-3", "reopened VAQ-12 AC-3".
func criterionSentence(e EventView) string {
	n, _ := e.Payload["number"].(float64)
	ac := fmt.Sprintf("%s AC-%d", e.TicketKey, int64(n))
	switch state, _ := e.Payload["state"].(string); state {
	case core.CriterionWaived:
		return "waived " + ac
	case core.CriterionOpen:
		return "reopened " + ac
	default:
		return "marked " + ac + " met"
	}
}

// change reads one field's string from and to out of a payload's changes.
func change(p map[string]any, field string) (from, to string, ok bool) {
	changes, _ := p["changes"].(map[string]any)
	c, _ := changes[field].(map[string]any)
	if c == nil {
		return "", "", false
	}
	from, _ = c["from"].(string)
	to, _ = c["to"].(string)
	return from, to, true
}

// projectUpdated is a project.updated sentence: the agent workflow turned
// on or off and the tier map changed, when they did, a removed icon image,
// or an icon change on its own, else "updated project VAQ".
func projectUpdated(e EventView) string {
	changes, _ := e.Payload["changes"].(map[string]any)
	_, tierMap := changes["tier_map"]
	var out string
	if c, ok := changes["workflow"].(map[string]any); ok {
		state := "off"
		if on, _ := c["to"].(bool); on {
			state = "on"
		}
		out = "turned the agent workflow " + state + " in " + e.ProjectKey
		if tierMap {
			out += " and changed its tier map"
		}
		return out
	}
	if tierMap {
		return "changed the tier map of " + e.ProjectKey
	}
	if _, removed := changes["icon_image"]; removed {
		return "removed the icon image of " + e.ProjectKey
	}
	if _, icon := changes["icon"]; icon && len(changes) == 1 {
		return "changed the icon of " + e.ProjectKey
	}
	return "updated project " + e.ProjectKey
}

// joinAnd is "a", "a and b", "a, b and c".
func joinAnd(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(slices.Clone(xs[:len(xs)-1]), ", ") + " and " + xs[len(xs)-1]
}

// refTarget is a reference event's target with its anchor.
func refTarget(e EventView) string {
	t, _ := e.Payload["target"].(string)
	if a, _ := e.Payload["anchor"].(string); a != "" {
		t += "#" + a
	}
	return t
}

// eventIcons are the glyphs for event kinds that don't follow their prefix.
var eventIcons = map[string]string{
	core.EvTicketCreated: "plus", core.EvTicketUpdated: "edit", core.EvTicketReordered: "moved", core.EvTicketMoved: "moved",
	core.EvProjectDeleted: "delete", core.EvStatusDeleted: "delete", core.EvCommentDeleted: "delete",
	core.EvLinkDeleted: "delete", core.EvRefRemoved: "delete", core.EvActorCreated: "person", core.EvActorUpdated: "person",
	core.EvProjectLinked: "link", core.EvProjectUnlinked: "delete",
	core.EvTagMerged: "merge", core.EvTagDeleted: "delete",
	core.EvTicketClaimed: "claim", core.EvTicketReleased: "unclaim", core.EvClaimLapsed: "lapsed",
	core.EvSessionStarted: "agent", core.EvSessionEnded: "agent", core.EvSessionLapsed: "lapsed",
	core.EvWorkLogged: "worklog", core.EvCriterionUpdated: "criterion",
	core.EvRunRemoved: "delete", core.EvRunMerged: "merge",
	core.EvAuditRecorded:    "audit",
	core.EvViewDeleted:      "delete",
	core.EvOwnerPasswordSet: "person",
}

// prefixIcons are the glyphs for each kind's first word.
var prefixIcons = map[string]string{
	"project": "project", "status": "settings", "milestone": "milestone",
	"comment": "comment", "attachment": "attachment", "link": "link", "token": "token", "tag": "tag",
	"plan": "plan", "brief": "brief", "decision": "decision", "ref": "link", "run": "run", "view": "view",
}

// EventIcon is the glyph an activity line starts with.
func EventIcon(kind string) string {
	if i, ok := eventIcons[kind]; ok {
		return i
	}
	prefix, _, _ := strings.Cut(kind, ".")
	if i, ok := prefixIcons[prefix]; ok {
		return i
	}
	return "activity"
}

// viewUpdated is a view.updated sentence (AB-R8): a rename names the old
// and new names; a changed query names the view.
func viewUpdated(e EventView) string {
	changes, _ := e.Payload["changes"].(map[string]any)
	if names, _ := changes["name"].([]any); len(names) == 2 {
		from, _ := names[0].(string)
		to, _ := names[1].(string)
		return "renamed the view " + from + " to " + to
	}
	name, _ := e.Payload["name"].(string)
	return "changed the view " + name
}

// actorUpdated is an actor.updated sentence (VAQ-149): a display name set
// or cleared, or an avatar added, replaced or removed.
func actorUpdated(e EventView) string {
	if _, to, ok := change(e.Payload, "display_name"); ok {
		if to == "" {
			return "cleared their display name"
		}
		return "changed their display name to " + to
	}
	changes, _ := e.Payload["changes"].(map[string]any)
	if c, ok := changes["avatar"].(map[string]any); ok {
		switch {
		case c["to"] == nil:
			return "removed their avatar"
		case c["from"] == nil:
			return "added an avatar"
		}
		return "changed their avatar"
	}
	return "updated their profile"
}

// ParseMeta decodes an event's stored meta; a bad one, or none, is nil.
func ParseMeta(raw string) map[string]string {
	var m map[string]string
	if json.Unmarshal([]byte(raw), &m) != nil || len(m) == 0 {
		return nil
	}
	return m
}

// Badge is an agent's harness and model as recorded ("claude-code · opus"),
// "" for a person or an event that recorded neither.
func (e EventView) Badge() string {
	if e.ActorKind != "agent" {
		return ""
	}
	var parts []string
	for _, k := range []string{"harness", "model"} {
		if v := e.Meta[k]; v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " · ")
}

// Via is where an event came from as recorded: "via cli", then the other
// fields that were: "client vaquero-cli/1 · harness x · model y · run R ·
// session S". "" when nothing was recorded.
func (e EventView) Via() string {
	if len(e.Meta) == 0 {
		return ""
	}
	out := "via " + e.Meta["surface"]
	if e.Meta["surface"] == "" {
		out = "via unknown"
	}
	for _, k := range []string{"client", "harness", "model", "run", "session"} {
		if v := e.Meta[k]; v != "" {
			out += " · " + k + " " + v
		}
	}
	return out
}

// Change is one field of a ticket or project change, before and after.
type Change struct{ Field, From, To string }

// Changes lists the fields an event changed with their old and new values.
// A description edit is not inlined: BodyEdited says it happened.
func Changes(e EventView) (list []Change, bodyEdited bool) {
	changes, _ := e.Payload["changes"].(map[string]any)
	seen := map[string]bool{}
	add := func(field, label string) {
		c, ok := changes[field].(map[string]any)
		if !ok {
			return
		}
		seen[field] = true
		if field == "body" {
			bodyEdited = true
			return
		}
		list = append(list, Change{Field: label, From: changeValue(c["from"]), To: changeValue(c["to"])})
	}
	for _, f := range fieldWords {
		add(f[0], f[1])
	}
	var rest []string
	for k := range changes {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	for _, k := range rest {
		add(k, strings.ReplaceAll(k, "_", " "))
	}
	if _, ok := e.Payload["body_before"]; ok {
		bodyEdited = true
	}
	if _, ok := e.Payload["body_too_long"]; ok {
		bodyEdited = true
	}
	return list, bodyEdited
}

// changeValue words one side of a change.
func changeValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "none"
	case string:
		if x == "" {
			return "none"
		}
		return x
	case bool:
		if x {
			return "on"
		}
		return "off"
	case float64:
		return fmt.Sprint(int64(x))
	case []any:
		if len(x) == 0 {
			return "none"
		}
		parts := make([]string, len(x))
		for i, p := range x {
			parts[i] = changeValue(p)
		}
		return strings.Join(parts, ", ")
	}
	return "changed"
}

// entryID is a work.logged event's entry id.
func (e EventView) entryID() string {
	id, _ := e.Payload["entry_id"].(string)
	return id
}
