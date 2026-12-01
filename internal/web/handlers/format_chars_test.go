package handlers_test

import "testing"

// VAQ-327: a bidi override in a one-line label is refused on the API and
// through MCP, as core refuses it.
func TestFormatCharactersRefusedOnSurfaces(t *testing.T) {
	e, tok := agentEnv(t)
	c := e.Client()
	c.Agent = "claude"
	for field, body := range map[string]map[string]any{
		"branch":   {"branch": "main\u202e"},
		"worktree": {"worktree": "/src/v\u2066"},
		"harness":  {"harness": "claude\u200b"},
	} {
		r := c.API("POST", "/api/v1/sessions", tok, body)
		if r.Status != 422 {
			t.Errorf("session %s: %d %s", field, r.Status, r.Body)
		}
	}
	if r := c.API("POST", "/api/v1/projects/VAQ/tickets", tok, map[string]any{"title": "x\u202ey"}); r.Status != 422 {
		t.Errorf("ticket title: %d %s", r.Status, r.Body)
	}
	cs := mcpConnect(t, e, tok, "claude")
	if res, text := mcpCall(t, cs, "create_ticket", map[string]any{"project": "VAQ", "title": "x\u202ey"}); !res.IsError {
		t.Errorf("create_ticket: %s", text)
	}
	if res, text := mcpCall(t, cs, "create_ticket", map[string]any{"project": "VAQ", "title": "x", "tags": []string{"a\u200fb"}}); !res.IsError {
		t.Errorf("create_ticket tag: %s", text)
	}
}
