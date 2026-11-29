package handlers_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

func TestEventsAPIFilters(t *testing.T) {
	_, c, tok, after := eventsWorld(t)
	get := func(q string) ([]api.Event, *webtest.Response) {
		r := c.API("GET", "/api/v1/events?"+q, tok, nil)
		var evs []api.Event
		if r.Status == 200 {
			decode(t, r.Body, &evs)
		}
		return evs, r
	}
	base := fmt.Sprintf("after=%d", after)
	all, _ := get(base)
	for _, tc := range []struct {
		q    string
		want func(api.Event) bool
	}{
		{"project=VAQ", func(e api.Event) bool { return e.Project == "VAQ" }},
		{"who=agents", func(e api.Event) bool { return e.Actor == "claude" }},
		{"who=agent:claude", func(e api.Event) bool { return e.Actor == "claude" }},
		{"who=owner", func(e api.Event) bool { return e.Actor == "Owner" }},
		{"kind=comments", func(e api.Event) bool { return e.Kind == "comment.created" }},
		{"kind=comments&kind=links", func(e api.Event) bool { return e.Kind == "comment.created" || e.Kind == "link.created" }},
		{"ticket=vaq-2", func(e api.Event) bool { return e.Ticket == "VAQ-2" || e.Kind == "link.created" }},
		{"from=2026-11-18&to=2026-11-18", func(e api.Event) bool { return true }},
	} {
		evs, r := get(base + "&" + tc.q)
		if r.Status != 200 || len(evs) == 0 {
			t.Fatalf("%s: %d, %d events", tc.q, r.Status, len(evs))
		}
		for i, e := range evs {
			if !tc.want(e) {
				t.Errorf("%s: %+v", tc.q, e)
			}
			if i > 0 && evs[i-1].Seq > e.Seq {
				t.Errorf("%s: not oldest first", tc.q)
			}
		}
	}
	if evs, _ := get("project=VAQ&kind=comments"); len(evs) != 2 {
		t.Fatalf("%d", len(evs))
	}
	if evs, _ := get("to=2026-11-17"); len(evs) != 0 {
		t.Fatalf("%d events before the day", len(evs))
	}
	// before: the page below the bound, oldest first, with more.
	last := all[len(all)-1].Seq
	evs, r := get(fmt.Sprintf("before=%d&limit=2&project=VAQ", last))
	if len(evs) != 2 || evs[0].Seq > evs[1].Seq || evs[1].Seq >= last || r.Header.Get("Vaquero-More") != "true" {
		t.Fatalf("%+v more=%q", evs, r.Header.Get("Vaquero-More"))
	}
	evs, r = get(fmt.Sprintf("before=%d&project=VAQ", last))
	if r.Header.Get("Vaquero-More") != "" {
		t.Fatalf("more with nothing more: %d", len(evs))
	}
	// newest with a filter: the newest of what matches, oldest first.
	evs, _ = get("newest=2&kind=comments")
	if len(evs) != 2 || evs[0].Seq > evs[1].Seq || evs[1].Seq != last {
		t.Fatalf("%+v", evs)
	}
	// Forward paging says more too.
	if _, r := get(base + "&limit=1&project=VAQ"); r.Header.Get("Vaquero-More") != "true" || r.Header.Get("Vaquero-Seq") == "" {
		t.Fatalf("%v", r.Header)
	}
	for q, field := range map[string]string{
		"kind=bogus": "kind", "who=agent:nobody": "who", "ticket=VAQ-99999": "ticket", "from=2026-13-01": "from",
		"to=soon": "to", "before=abc": "before", "project=NOPE": "project",
		"from=2026-11-19&to=2026-11-18": "from", "before=5&after=2": "before",
	} {
		r := c.API("GET", "/api/v1/events?"+q, tok, nil)
		if r.Status != 422 || !strings.Contains(r.Body, `"`+field+`"`) {
			t.Errorf("%s: %d %s", q, r.Status, r.Body)
		}
	}
}
