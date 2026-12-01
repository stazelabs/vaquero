package templates

import (
	"slices"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/markdown"
)

// VAQ-226, AA-R7: a sentence's unlinked parts go through the page's links:
// a resolved key links, one that doesn't stays text, and with no links the
// parts are what they were.
func TestEventPartsUseThePageLinks(t *testing.T) {
	e := EventView{Kind: core.EvTicketMoved, ProjectKey: "OTH", TicketKey: "OTH-2", Payload: map[string]any{"from": "VAQ-1", "to": "OTH-2", "from_project": "VAQ", "to_project": "OTH"}}
	plain := EventParts(e)
	if len(plain) != 1 || plain[0].Href != "" {
		t.Fatalf("without links: %+v", plain)
	}
	if got := EventFound(e); len(got) != 1 || got[0] != plain[0].Text {
		t.Fatalf("EventFound %q", got)
	}
	e.Links = markdown.Links{Tickets: map[string]markdown.Target{"VAQ-1": {Href: "/t/OTH-2", Title: "OTH-2 · x"}}}
	var text string
	var linked []string
	for _, p := range EventParts(e) {
		text += p.Text
		if p.Href != "" {
			linked = append(linked, p.Text+"->"+p.Href)
		}
	}
	if text != plain[0].Text || !slices.Equal(linked, []string{"VAQ-1->/t/OTH-2"}) {
		t.Fatalf("%q %v", text, linked)
	}
}

func TestEveryEventKindHasWording(t *testing.T) {
	kinds := core.EventKinds()
	if len(kinds) < 20 {
		t.Fatalf("only %d kinds", len(kinds))
	}
	for _, k := range kinds {
		e := EventView{Kind: k, ProjectKey: "VAQ", TicketKey: "VAQ-1", Payload: map[string]any{"name": "x", "kind": "blocks", "to": "VAQ-2"}}
		if s := EventSentence(e); s == "made a change" || s == "" {
			t.Errorf("%s has no wording", k)
		}
	}
	if s := EventSentence(EventView{Kind: "nope.nope"}); s != "made a change" {
		t.Fatalf("unknown kind: %q", s)
	}
}

func TestCriterionWording(t *testing.T) {
	for want, state := range map[string]string{
		"marked VAQ-12 AC-3 met": "met", "waived VAQ-12 AC-3": "waived", "reopened VAQ-12 AC-3": "open",
	} {
		e := EventView{Kind: core.EvCriterionUpdated, TicketKey: "VAQ-12", Payload: map[string]any{"number": float64(3), "state": state}}
		if got := EventSentence(e); got != want {
			t.Errorf("%s: %q, want %q", state, got, want)
		}
	}
}

func TestSessionWording(t *testing.T) {
	for want, e := range map[string]EventView{
		"started session claude-2 on main": {Kind: core.EvSessionStarted, Payload: map[string]any{"name": "claude-2", "branch": "main"}},
		"started session claude":           {Kind: core.EvSessionStarted, Payload: map[string]any{"name": "claude"}},
		"ended session claude":             {Kind: core.EvSessionEnded, Payload: map[string]any{"name": "claude"}},
		"let session claude lapse":         {Kind: core.EvSessionLapsed, Payload: map[string]any{"name": "claude"}},
	} {
		if got := EventSentence(e); got != want {
			t.Errorf("%s: %q, want %q", e.Kind, got, want)
		}
	}
}

// VAQ-137: the run events' sentences and glyphs.
func TestRunWording(t *testing.T) {
	two := []any{map[string]any{"ticket_id": "a"}, map[string]any{"ticket_id": "b"}}
	for want, e := range map[string]EventView{
		"made run run-w":    {Kind: core.EvRunCreated, Payload: map[string]any{"name": "run-w"}},
		"changed run run-w": {Kind: core.EvRunUpdated, Payload: map[string]any{"name": "run-w"}},
		"removed run run-w": {Kind: core.EvRunRemoved, Payload: map[string]any{"name": "run-w"}},
		"run-w reached main; 2 tickets moved to Done": {Kind: core.EvRunMerged, Payload: map[string]any{"name": "run-w", "moved": two}},
		"run-w reached main; 1 ticket moved to Done":  {Kind: core.EvRunMerged, Payload: map[string]any{"name": "run-w", "moved": two[:1]}},
		"run-w reached main; 0 tickets moved to Done": {Kind: core.EvRunMerged, Payload: map[string]any{"name": "run-w"}},
	} {
		if got := EventSentence(e); got != want {
			t.Errorf("%s: %q, want %q", e.Kind, got, want)
		}
	}
	for kind, want := range map[string]string{core.EvRunCreated: "run", core.EvRunUpdated: "run", core.EvRunRemoved: "delete", core.EvRunMerged: "merge"} {
		if got := EventIcon(kind); got != want {
			t.Errorf("%s: icon %q, want %q", kind, got, want)
		}
	}
}

// VAQ-105, AC-R7: the audit.recorded sentence says how many tickets were filed.
func TestAuditWording(t *testing.T) {
	ids := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = "id"
		}
		return out
	}
	for want, e := range map[string]EventView{
		"recorded a QA audit: no tickets filed":        {Kind: core.EvAuditRecorded, Payload: map[string]any{"kind": "qa", "ticket_ids": ids(0)}},
		"recorded a hygiene audit: 1 ticket filed":     {Kind: core.EvAuditRecorded, Payload: map[string]any{"kind": "hygiene", "ticket_ids": ids(1)}},
		"recorded a continuity audit: 3 tickets filed": {Kind: core.EvAuditRecorded, Payload: map[string]any{"kind": "continuity", "ticket_ids": ids(3)}},
		"recorded a docs audit: no tickets filed":      {Kind: core.EvAuditRecorded, Payload: map[string]any{"kind": "docs"}},
	} {
		if got := EventSentence(e); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := EventIcon(core.EvAuditRecorded); got != "audit" {
		t.Errorf("icon %q", got)
	}
}

// Consecutive work.logged lines by one actor on one ticket fold into one
// line; another actor's line or another ticket's ends the run.
func TestFoldWorkLog(t *testing.T) {
	logged := func(actor, key string) EventView {
		return EventView{Kind: core.EvWorkLogged, Actor: actor, ActorID: actor, TicketKey: key}
	}
	var evs []EventView
	for range 5 {
		evs = append(evs, logged("claude", "VAQ-1"))
	}
	evs = append(evs, logged("codex", "VAQ-1"))
	got := FoldWorkLog(evs)
	if len(got) != 2 {
		t.Fatalf("%d lines, want 2: %+v", len(got), got)
	}
	if s := EventSentence(got[0]); s != "logged 5 entries on VAQ-1" {
		t.Fatalf("folded: %q", s)
	}
	if s := EventSentence(got[1]); s != "logged work on VAQ-1" {
		t.Fatalf("codex's: %q", s)
	}

	broken := []EventView{logged("claude", "VAQ-1"), logged("claude", "VAQ-1"), logged("claude", "VAQ-2"), logged("claude", "VAQ-1")}
	got = FoldWorkLog(broken)
	var words []string
	for _, e := range got {
		words = append(words, EventSentence(e))
	}
	if want := []string{"logged 2 entries on VAQ-1", "logged work on VAQ-2", "logged work on VAQ-1"}; !slices.Equal(words, want) {
		t.Fatalf("broken run: %q, want %q", words, want)
	}
	// Any other event ends a run too, and is kept as it is.
	mixed := FoldWorkLog([]EventView{logged("claude", "VAQ-1"), {Kind: core.EvCommentCreated, ActorID: "claude", TicketKey: "VAQ-1"}, logged("claude", "VAQ-1")})
	if len(mixed) != 3 {
		t.Fatalf("a comment between: %d lines, want 3", len(mixed))
	}
}

func TestJoinAnd(t *testing.T) {
	for want, in := range map[string][]string{"": nil, "a": {"a"}, "a and b": {"a", "b"}, "a, b and c": {"a", "b", "c"}} {
		if got := joinAnd(in); got != want {
			t.Errorf("%v → %q", in, got)
		}
	}
}

func TestAttachmentWording(t *testing.T) {
	p := map[string]any{"name": "shot.png"}
	if got := EventSentence(EventView{Kind: core.EvAttachmentAdded, TicketKey: "VAQ-3", Payload: p}); got != "attached shot.png to VAQ-3" {
		t.Fatal(got)
	}
	if got := EventSentence(EventView{Kind: core.EvAttachmentDeleted, TicketKey: "VAQ-3", Payload: p}); got != "removed the attachment shot.png from VAQ-3" {
		t.Fatal(got)
	}
	if EventIcon(core.EvAttachmentAdded) != "attachment" || EventIcon(core.EvAttachmentDeleted) != "attachment" {
		t.Fatal("icon")
	}
}

func TestLinkWordingTakesTheReadersSide(t *testing.T) {
	e := func(kind, reader string) EventView {
		return EventView{Kind: core.EvLinkCreated, TicketKey: "VAQ-2", Reader: reader, Payload: map[string]any{"kind": kind, "to": "VAQ-1"}}
	}
	for _, c := range []struct {
		kind, reader, want string
	}{
		{"blocks", "", "marked VAQ-2 as blocking VAQ-1"},
		{"blocks", "VAQ-2", "marked this ticket as blocking VAQ-1"},
		{"blocks", "VAQ-1", "marked VAQ-2 as blocking this ticket"},
		{"duplicates", "VAQ-1", "marked VAQ-2 as a duplicate of this ticket"},
		{"duplicates", "VAQ-2", "marked this ticket as a duplicate of VAQ-1"},
		{"relates", "VAQ-1", "related VAQ-2 to this ticket"},
	} {
		if got := EventSentence(e(c.kind, c.reader)); got != c.want {
			t.Errorf("%s as %q: %q, want %q", c.kind, c.reader, got, c.want)
		}
	}
	d := EventView{Kind: core.EvLinkDeleted, TicketKey: "VAQ-2", Reader: "VAQ-1", Payload: map[string]any{"to": "VAQ-1"}}
	if got := EventSentence(d); got != "removed a link from VAQ-2 to this ticket" {
		t.Fatal(got)
	}
}

func TestTagWording(t *testing.T) {
	for _, c := range []struct {
		kind string
		p    map[string]any
		want string
	}{
		{core.EvTagRenamed, map[string]any{"from": "bug", "to": "defect", "tickets": 1.0}, "renamed tag bug to defect in VAQ (1 ticket)"},
		{core.EvTagMerged, map[string]any{"from": "bug", "to": "ui", "tickets": 3.0}, "merged tag bug into ui in VAQ (3 tickets)"},
		{core.EvTagDeleted, map[string]any{"name": "bug", "tickets": 2.0}, "deleted tag bug from VAQ (2 tickets)"},
	} {
		if got := EventSentence(EventView{Kind: c.kind, ProjectKey: "VAQ", Payload: c.p}); got != c.want {
			t.Errorf("%s: %q, want %q", c.kind, got, c.want)
		}
	}
	if EventIcon(core.EvTagRenamed) != "tag" || EventIcon(core.EvTagMerged) != "merge" || EventIcon(core.EvTagDeleted) != "delete" {
		t.Error("tag icons")
	}
}

// VAQ-161: giving up a claim is "unclaim"; "release" means a version.
func TestUnclaimWording(t *testing.T) {
	e := EventView{Kind: core.EvTicketReleased, ProjectKey: "VAQ", TicketKey: "VAQ-12", Payload: map[string]any{}}
	if got := EventSentence(e); got != "unclaimed VAQ-12" {
		t.Errorf("got %q", got)
	}
	if got := EventIcon(core.EvTicketReleased); got != "unclaim" {
		t.Errorf("icon %q", got)
	}
}

func TestDecisionWording(t *testing.T) {
	ev := func(kind string, p map[string]any, ticket string) EventView {
		return EventView{Kind: kind, ProjectKey: "VAQ", TicketKey: ticket, Payload: p}
	}
	group := []any{"a", "b", "c"}
	for _, c := range []struct {
		e    EventView
		want string
	}{
		{ev(core.EvDecisionAsked, map[string]any{"kind": "question", "ticket_ids": []any{"a"}}, "VAQ-3"), "asked a question about VAQ-3"},
		{ev(core.EvDecisionAsked, map[string]any{"kind": "question", "ticket_ids": []any{}}, ""), "asked a question in VAQ"},
		{ev(core.EvDecisionAsked, map[string]any{"kind": "approval", "subject": "plan", "ticket_ids": group}, ""), "asked to approve the plan for 3 tickets in VAQ"},
		{ev(core.EvDecisionAsked, map[string]any{"kind": "approval", "subject": "release", "ticket_ids": []any{}}, ""), "asked to approve a release in VAQ"},
		{ev(core.EvDecisionRuled, map[string]any{"kind": "ruling", "answer": "light", "ticket_ids": []any{"a"}}, "VAQ-3"), "made a ruling on VAQ-3: light"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "question", "answer": "By age", "ticket_ids": []any{"a"}}, "VAQ-3"), "answered a question about VAQ-3: By age"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "question", "answer": "By age", "relayed": true, "relayed_by": "builder", "ticket_ids": []any{"a"}}, "VAQ-3"), "answered a question about VAQ-3: By age (relayed by builder)"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "approval", "subject": "plan", "answer": "Approve", "approved": true, "ticket_ids": group}, ""), "approved the plan for 3 tickets in VAQ"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "approval", "subject": "merge", "answer": "Not yet", "ticket_ids": []any{"a"}}, "VAQ-3"), "answered the request to approve a merge for VAQ-3: Not yet"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "ruling", "answer": "heavy", "overruled": map[string]any{"answer": "light"}, "ticket_ids": []any{"a"}}, "VAQ-3"), "overruled a ruling on VAQ-3: heavy"},
		{ev(core.EvDecisionWithdrawn, map[string]any{"kind": "question", "ticket_ids": []any{"a"}}, "VAQ-3"), "withdrew a question about VAQ-3"},
		{ev(core.EvDecisionWithdrawn, map[string]any{"kind": "approval", "subject": "plan", "ticket_ids": []any{"a"}}, "VAQ-3"), "withdrew the request to approve the plan for VAQ-3"},
		// Move on or hold (VAQ-222).
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "question", "answer": "By age", "held": false, "moved": []any{map[string]any{"ticket_id": "a", "from_status": "Backlog", "to_status": "Todo"}}, "ticket_ids": []any{"a"}}, "VAQ-3"), "answered a question about VAQ-3: By age, and moved VAQ-3 to Todo"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "question", "answer": "By age", "moved": []any{map[string]any{"ticket_id": "a", "to_status": "Todo"}, map[string]any{"ticket_id": "b", "to_status": "Todo"}}, "ticket_ids": []any{"a", "b"}}, ""), "answered a question about 2 tickets in VAQ: By age, and moved 2 tickets to Todo"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "question", "answer": "By age", "held": true, "ticket_ids": []any{"a"}}, "VAQ-3"), "answered a question about VAQ-3: By age, and held it"},
		{ev(core.EvDecisionAnswered, map[string]any{"kind": "approval", "subject": "plan", "answer": "Approve", "approved": true, "held": true, "ticket_ids": []any{"a"}}, "VAQ-3"), "approved the plan for VAQ-3, and held it"},
		{ev(core.EvDecisionResumed, map[string]any{"kind": "question", "answer": "By age", "moved": []any{map[string]any{"ticket_id": "a", "from_status": "Backlog", "to_status": "Todo"}}, "ticket_ids": []any{"a"}}, "VAQ-3"), "resumed a question about VAQ-3, and moved VAQ-3 to Todo"},
		{ev(core.EvDecisionResumed, map[string]any{"kind": "approval", "subject": "release", "answer": "Approve", "relayed": true, "relayed_by": "builder", "ticket_ids": []any{"a"}}, "VAQ-3"), "resumed the approval of a release for VAQ-3 (relayed by builder)"},
	} {
		if got := EventSentence(c.e); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	if EventIcon(core.EvDecisionAnswered) != "decision" || EventIcon(core.EvDecisionResumed) != "decision" {
		t.Error("icon")
	}
}

func TestWorkflowWording(t *testing.T) {
	ch := func(c map[string]any) EventView {
		return EventView{Kind: core.EvProjectUpdated, ProjectKey: "VAQ", Payload: map[string]any{"changes": c}}
	}
	for want, e := range map[string]EventView{
		"turned the agent workflow on in VAQ":                          ch(map[string]any{"workflow": map[string]any{"from": false, "to": true}}),
		"turned the agent workflow off in VAQ":                         ch(map[string]any{"workflow": map[string]any{"from": true, "to": false}}),
		"turned the agent workflow on in VAQ and changed its tier map": ch(map[string]any{"workflow": map[string]any{"from": false, "to": true}, "tier_map": map[string]any{}}),
		"changed the tier map of VAQ":                                  ch(map[string]any{"tier_map": map[string]any{}}),
		"updated project VAQ":                                          ch(map[string]any{"name": map[string]any{"from": "A", "to": "B"}}),
	} {
		if got := EventSentence(e); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// VAQ-134: on a ticket's history a tag event reads as what happened to the
// ticket's tag; on the Activity page it keeps the project and the count.
func TestTagWordingOnTicketHistory(t *testing.T) {
	ids := []any{"a"}
	for _, tc := range []struct {
		kind    string
		payload map[string]any
		history string
		feed    string
	}{
		{core.EvTagRenamed, map[string]any{"from": "bug", "to": "defect", "tickets": 1.0, "ticket_ids": ids}, "renamed tag bug → defect", "renamed tag bug to defect in VAQ (1 ticket)"},
		{core.EvTagMerged, map[string]any{"from": "bugs", "to": "bug", "tickets": 1.0, "ticket_ids": ids}, "merged tag bugs into bug", "merged tag bugs into bug in VAQ (1 ticket)"},
		{core.EvTagDeleted, map[string]any{"name": "wontfix", "tickets": 1.0, "ticket_ids": ids}, "deleted tag wontfix", "deleted tag wontfix from VAQ (1 ticket)"},
	} {
		e := EventView{Kind: tc.kind, ProjectKey: "VAQ", Payload: tc.payload}
		if got := EventSentence(e); got != tc.feed {
			t.Errorf("feed %q, want %q", got, tc.feed)
		}
		e.Reader = "VAQ-1"
		if got := EventSentence(e); got != tc.history {
			t.Errorf("history %q, want %q", got, tc.history)
		}
	}
}

func TestMovedWording(t *testing.T) {
	p := map[string]any{"from": "VAQ-4", "to": "OTH-2", "from_project": "VAQ", "to_project": "OTH",
		"sub_tickets": []any{map[string]any{}, map[string]any{}}, "open_decisions": float64(1)}
	if got := EventSentence(EventView{Kind: core.EvTicketMoved, TicketKey: "OTH-2", Payload: p}); got != "moved VAQ-4 to OTH as OTH-2 with 2 sub-tickets; 1 open decision stays in VAQ" {
		t.Fatal(got)
	}
	p = map[string]any{"from": "VAQ-4", "to": "OTH-2", "from_project": "VAQ", "to_project": "OTH", "sub_tickets": []any{}}
	if got := EventSentence(EventView{Kind: core.EvTicketMoved, Payload: p}); got != "moved VAQ-4 to OTH as OTH-2" {
		t.Fatal(got)
	}
}

// VAQ-119: a project link reads as what it says about the two projects.
func TestProjectLinkWording(t *testing.T) {
	for _, tc := range []struct{ kind, link, want string }{
		{core.EvProjectLinked, "depends on", "noted that VAQ depends on OTH"},
		{core.EvProjectLinked, "relates", "noted that VAQ relates to OTH"},
		{core.EvProjectUnlinked, "depends on", "removed the note that VAQ depends on OTH"},
		{core.EvProjectUnlinked, "relates", "removed the note that VAQ relates to OTH"},
	} {
		e := EventView{Kind: tc.kind, ProjectKey: "VAQ", Payload: map[string]any{"kind": tc.link, "to": "OTH"}}
		if got := EventSentence(e); got != tc.want {
			t.Errorf("%s %s: %q", tc.kind, tc.link, got)
		}
	}
	if EventIcon(core.EvProjectLinked) != "link" || EventIcon(core.EvProjectUnlinked) != "delete" {
		t.Fatal("icon")
	}
}

// VAQ-136: a reference event names its kind, target and anchor.
func TestRefEventWording(t *testing.T) {
	p := map[string]any{"kind": "design", "target": "docs/d.md", "anchor": "top"}
	for _, tc := range []struct{ kind, want string }{
		{core.EvRefAdded, "added the design reference docs/d.md#top to VAQ-1"},
		{core.EvRefRemoved, "removed the design reference docs/d.md#top from VAQ-1"},
	} {
		if got := EventSentence(EventView{Kind: tc.kind, TicketKey: "VAQ-1", Payload: p}); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.kind, got, tc.want)
		}
	}
	if got := EventSentence(EventView{Kind: core.EvRefAdded, TicketKey: "VAQ-1", Payload: map[string]any{"kind": "other", "target": "https://example.com/"}}); got != "added the other reference https://example.com/ to VAQ-1" {
		t.Errorf("no anchor: %q", got)
	}
}

// VAQ-6, AD-R17: a ticket created with a draft's files says how many.
func TestCreatedWithFilesSentence(t *testing.T) {
	mk := func(payload string) EventView {
		return EventView{Kind: core.EvTicketCreated, TicketKey: "VAQ-3", ProjectKey: "VAQ", Payload: ParsePayload(payload)}
	}
	for _, tc := range []struct{ payload, want string }{
		{`{"title":"Plain"}`, "created VAQ-3 Plain"},
		{`{"title":"One","attachments":[{"id":"A","name":"a.png"}]}`, "created VAQ-3 with 1 file"},
		{`{"title":"Two","attachments":[{"id":"A","name":"a.png"},{"id":"B","name":"b.png"}]}`, "created VAQ-3 with 2 files"},
	} {
		if got := EventSentence(mk(tc.payload)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.payload, got, tc.want)
		}
	}
}
