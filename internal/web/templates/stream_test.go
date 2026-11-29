package templates

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
)

// streamEv builds an event at min minutes past 12:00 UTC.
func streamEv(seq int64, min int, actor, actorKind, kind, ticket string, payload map[string]any) EventView {
	return EventView{
		Seq: seq, At: time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC).Add(time.Duration(min) * time.Minute),
		Actor: actor, ActorID: "id-" + actor, ActorKind: actorKind, Kind: kind,
		ProjectKey: "VAQ", TicketKey: ticket, Payload: payload,
	}
}

func newest(evs ...EventView) []EventView {
	slices.SortFunc(evs, func(a, b EventView) int { return int(b.Seq - a.Seq) })
	return evs
}

// Review focus 3: folding at its edges (X-R1, X-R5).
func TestFoldStream(t *testing.T) {
	var evs []EventView
	seq := int64(0)
	add := func(min int, actor, kind, ticket string, p map[string]any) {
		seq++
		k := "agent"
		if actor == "owner" {
			k = "human"
		}
		evs = append(evs, streamEv(seq, min, actor, k, kind, ticket, p))
	}
	for i := range 6 {
		add(i, "claude", core.EvWorkLogged, "VAQ-1", nil)
		if i == 2 { // VAQ-2's events interleaved don't break VAQ-1's run
			add(i, "claude", core.EvCommentCreated, "VAQ-2", nil)
		}
	}
	add(6, "claude", core.EvCommentCreated, "VAQ-1", nil)
	add(7, "claude", core.EvCommentCreated, "VAQ-1", nil)
	add(8, "owner", core.EvCommentCreated, "VAQ-1", nil)
	add(9, "claude", core.EvWorkLogged, "VAQ-1", nil)
	add(10, "claude", core.EvPlanRevised, "VAQ-1", map[string]any{"revision": float64(3)})
	add(10, "claude", core.EvTicketReordered, "VAQ-1", nil)
	add(11, "claude", core.EvTicketUpdated, "VAQ-1", map[string]any{"changes": map[string]any{"status": map[string]any{"from": "In progress", "to": "In review"}}})
	got := FoldStream(newest(evs...), 15*time.Minute)
	// claude's three after the owner's comment; the owner's; claude's
	// eight before it; and VAQ-2's one.
	if len(got) != 4 {
		t.Fatalf("%d lines, want 4: %+v", len(got), got)
	}
	if want := []string{"1 log entry", "plan rev 3", "moved to In review"}; !slices.Equal(got[0].Parts, want) || got[0].Key != "VAQ-1" || got[0].Actor != "claude" {
		t.Errorf("first line %+v, want parts %v", got[0], want)
	}
	if got[1].Parts != nil || got[1].Actor != "owner" || len(got[1].Sentence) == 0 {
		t.Errorf("the owner's line %+v", got[1])
	}
	if want := []string{"6 log entries", "2 comments"}; !slices.Equal(got[2].Parts, want) {
		t.Errorf("third line %+v, want parts %v", got[2], want)
	}
	if got[3].Key != "VAQ-2" || got[3].Parts != nil || len(got[3].Sentence) == 0 {
		t.Errorf("VAQ-2's single event reads as its sentence: %+v", got[3])
	}
	for _, l := range got {
		for _, p := range l.Parts {
			if strings.Contains(p, "reorder") {
				t.Errorf("a reorder shows: %+v", l)
			}
		}
	}
}

func TestFoldStreamGap(t *testing.T) {
	for _, tc := range []struct{ gap, lines int }{{15, 1}, {16, 2}} {
		evs := newest(
			streamEv(1, 0, "claude", "agent", core.EvWorkLogged, "VAQ-1", nil),
			streamEv(2, tc.gap, "claude", "agent", core.EvWorkLogged, "VAQ-1", nil),
		)
		if got := FoldStream(evs, 15*time.Minute); len(got) != tc.lines {
			t.Errorf("a %d-minute gap gives %d lines, want %d", tc.gap, len(got), tc.lines)
		}
	}
	// The gap is between neighbours in the run, so a long run stays one.
	var evs []EventView
	for i := range 6 {
		evs = append(evs, streamEv(int64(i+1), i*10, "claude", "agent", core.EvWorkLogged, "VAQ-1", nil))
	}
	got := FoldStream(newest(evs...), 15*time.Minute)
	if len(got) != 1 || !slices.Equal(got[0].Parts, []string{"6 log entries"}) {
		t.Errorf("%+v", got)
	}
}

// X-R5: the part order, singular and plural, per-project folding for an
// agent's events with no ticket, and a person's events never folded.
func TestFoldStreamParts(t *testing.T) {
	evs := newest(
		streamEv(1, 0, "claude", "agent", core.EvTicketClaimed, "VAQ-1", nil),
		streamEv(2, 1, "claude", "agent", core.EvTicketReleased, "VAQ-1", nil),
		streamEv(3, 2, "claude", "agent", core.EvClaimLapsed, "VAQ-1", nil),
		streamEv(4, 3, "claude", "agent", core.EvAttachmentAdded, "VAQ-1", nil),
		streamEv(5, 4, "claude", "agent", core.EvLinkCreated, "VAQ-1", nil),
		streamEv(6, 5, "claude", "agent", core.EvCommentCreated, "VAQ-1", nil),
		streamEv(7, 6, "claude", "agent", core.EvWorkLogged, "VAQ-1", nil),
	)
	got := FoldStream(evs, 15*time.Minute)
	want := []string{"1 log entry", "1 comment", "claimed", "gave up", "claim lapsed", "2 other changes"}
	if len(got) != 1 || !slices.Equal(got[0].Parts, want) {
		t.Fatalf("%+v, want parts %v", got, want)
	}
	if !got[0].At.Equal(evs[0].At) || got[0].Href != "/t/VAQ-1" {
		t.Errorf("line %+v", got[0])
	}

	proj := func(seq int64, min int, project string) EventView {
		e := streamEv(seq, min, "claude", "agent", core.EvSessionStarted, "", map[string]any{"name": "claude"})
		e.ProjectKey = project
		return e
	}
	got = FoldStream(newest(proj(1, 0, "VAQ"), proj(2, 1, "OTH"), proj(3, 2, "VAQ")), 15*time.Minute)
	if len(got) != 2 || got[0].Parts == nil || got[1].Parts != nil {
		t.Fatalf("two projects, the VAQ pair folded and OTH's single: %+v", got)
	}

	got = FoldStream(newest(
		streamEv(1, 0, "owner", "human", core.EvCommentCreated, "VAQ-1", nil),
		streamEv(2, 1, "owner", "human", core.EvCommentCreated, "VAQ-1", nil),
	), 15*time.Minute)
	if len(got) != 2 {
		t.Fatalf("a person's events folded: %+v", got)
	}
}
