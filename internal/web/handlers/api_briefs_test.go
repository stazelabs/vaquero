package handlers_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
)

type briefConflictBody struct {
	Error struct {
		Code, Message string
		Current       *api.Brief
	}
}

// VAQ-344: a project's brief over the API: written, revised, an earlier
// revision read with ?revision=, a stale save 409 with the brief as it is.
func TestAPIBriefRoundTripAndConflict409(t *testing.T) {
	_, c, tok := apiWorld(t)
	if r := c.API("GET", "/api/v1/projects/VAQ/brief", tok, nil); r.Status != 404 || !strings.Contains(r.Body, "VAQ has no brief.") {
		t.Fatalf("no brief: %d %s", r.Status, r.Body)
	}
	r := c.API("PUT", "/api/v1/projects/vaq/brief", tok, map[string]any{"body": "A tracker."})
	if r.Status != 200 {
		t.Fatalf("create: %d %s", r.Status, r.Body)
	}
	var b api.Brief
	decode(t, r.Body, &b)
	if b.Project != "VAQ" || b.Revision != 1 || b.Body != "A tracker." || b.UpdatedBy != "Owner" || b.UpdatedAt == "" {
		t.Fatalf("%+v", b)
	}
	r = c.API("PUT", "/api/v1/projects/VAQ/brief", tok, map[string]any{"body": "A tracker.\nFor agents.", "revision": 1})
	decode(t, r.Body, &b)
	if r.Status != 200 || b.Revision != 2 {
		t.Fatalf("revise: %d %s", r.Status, r.Body)
	}
	var got api.Brief
	decode(t, c.API("GET", "/api/v1/projects/VAQ/brief", tok, nil).Body, &got)
	if got != b {
		t.Fatalf("read back %+v, want %+v", got, b)
	}
	decode(t, c.API("GET", "/api/v1/projects/VAQ/brief?revision=1", tok, nil).Body, &got)
	if got.Revision != 1 || got.Body != "A tracker." || got.Project != "VAQ" {
		t.Fatalf("revision 1: %+v", got)
	}
	if r := c.API("GET", "/api/v1/projects/VAQ/brief?revision=3", tok, nil); r.Status != 404 || !strings.Contains(r.Body, "has no revision 3") {
		t.Errorf("revision 3: %d %s", r.Status, r.Body)
	}
	for _, q := range []string{"0", "x"} {
		if r := c.API("GET", "/api/v1/projects/VAQ/brief?revision="+q, tok, nil); r.Status != 422 {
			t.Errorf("revision=%s: %d %s", q, r.Status, r.Body)
		}
	}

	r = c.API("PUT", "/api/v1/projects/VAQ/brief", tok, map[string]any{"body": "Another take.", "revision": 1})
	var e briefConflictBody
	decode(t, r.Body, &e)
	if r.Status != 409 || e.Error.Code != "conflict" || e.Error.Current == nil || e.Error.Current.Revision != 2 || e.Error.Current.Body != "A tracker.\nFor agents." {
		t.Fatalf("stale: %d %s", r.Status, r.Body)
	}
	if r := c.API("PUT", "/api/v1/projects/VAQ/brief", tok, map[string]any{"body": "x", "revision": 0}); r.Status != 422 || !strings.Contains(r.Body, `"revision": "Send the revision you read`) {
		t.Fatalf("revision 0: %d %s", r.Status, r.Body)
	}
	if r := c.API("PUT", "/api/v1/projects/VAQ/brief", tok, map[string]any{"body": "Another take."}); r.Status != 409 {
		t.Fatalf("create over: %d %s", r.Status, r.Body)
	}
	r = c.API("PUT", "/api/v1/projects/VAQ/brief", tok, map[string]any{"body": " ", "revision": 2})
	var inv apiErrBody
	decode(t, r.Body, &inv)
	if r.Status != 422 || inv.Error.Fields["body"] != "Write the brief." {
		t.Fatalf("empty: %d %s", r.Status, r.Body)
	}
	if r := c.API("PUT", "/api/v1/projects/VAQ/brief", tok, map[string]any{"body": "x", "text": "y"}); r.Status != 400 {
		t.Fatalf("unknown field: %d %s", r.Status, r.Body)
	}
	if r := c.API("PUT", "/api/v1/projects/NOPE/brief", tok, map[string]any{"body": "x"}); r.Status != 404 {
		t.Fatalf("no project: %d %s", r.Status, r.Body)
	}

	// Events carry the revision, never the text.
	ev := c.API("GET", "/api/v1/events?newest=5", tok, nil).Body
	if strings.Contains(ev, "For agents") || !strings.Contains(ev, `"brief.revised"`) {
		t.Fatalf("events: %s", ev)
	}
	if !strings.Contains(ev, "revised the brief for VAQ (revision 2)") || !strings.Contains(ev, "wrote the brief for VAQ") {
		t.Fatalf("event text: %s", ev)
	}
}

func TestMCPBriefToolsMatchTheAPI(t *testing.T) {
	e, tok := agentEnv(t)
	c := e.Client()
	cs := mcpConnect(t, e, tok, "")
	res, text := mcpCall(t, cs, "save_brief", map[string]any{"project": "VAQ", "body": "First."})
	if res.IsError || !strings.Contains(text, `"revision": 1`) {
		t.Fatalf("save: %s", text)
	}
	res, text = mcpCall(t, cs, "save_brief", map[string]any{"project": "VAQ", "body": "Second.", "revision": 1})
	if res.IsError || !strings.Contains(text, `"revision": 2`) {
		t.Fatalf("revise: %s", text)
	}
	for _, tc := range []struct {
		args map[string]any
		path string
	}{
		{map[string]any{"project": "VAQ"}, "/api/v1/projects/VAQ/brief"},
		{map[string]any{"project": "VAQ", "revision": 1}, "/api/v1/projects/VAQ/brief?revision=1"},
	} {
		res, text := mcpCall(t, cs, "get_brief", tc.args)
		if res.IsError {
			t.Fatalf("get_brief: %s", text)
		}
		if want := c.API("GET", tc.path, tok, nil).Body; text != want {
			t.Errorf("get_brief %v:\n got %s\nwant %s", tc.args, text, want)
		}
		checkStructured(t, "get_brief", res, text)
	}
	res, text = mcpCall(t, cs, "save_brief", map[string]any{"project": "VAQ", "body": "Stale.", "revision": 1})
	if !res.IsError || !strings.Contains(text, "changed since you read it") {
		t.Fatalf("stale: %s", text)
	}
}
