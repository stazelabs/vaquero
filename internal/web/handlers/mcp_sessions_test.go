package handlers_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// sessionHeaders is headers plus Vaquero-Session, as vaquero mcp sends it.
type sessionHeaders struct {
	headers
	session string
}

func (h sessionHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Vaquero-Session", h.session)
	return h.headers.RoundTrip(r)
}

func mcpConnectInSession(t *testing.T, e *webtest.Env, token, agent, session string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: e.Server.URL + "/mcp", HTTPClient: &http.Client{Transport: sessionHeaders{headers{token, agent}, session}},
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// Run Y: the /mcp request's session reaches its tools: set_doing touches
// it, and a change made by a tool records its name.
func TestMCPToolsInASession(t *testing.T) {
	e, tok := agentEnv(t)
	s := startAs(t, e, tok, "builder", nil).Session
	cs := mcpConnectInSession(t, e, tok, "builder", s.ID)
	res, text := mcpCall(t, cs, "set_doing", map[string]any{"doing": "Planning VAQ-1"})
	if res.IsError || !strings.Contains(text, `"Planning VAQ-1"`) {
		t.Fatalf("%s", text)
	}
	if got := listed(t, e, tok, ""); len(got) != 1 || got[0].Doing != "Planning VAQ-1" {
		t.Fatalf("%+v", got)
	}
	if res, text := mcpCall(t, cs, "create_comment", map[string]any{"key": "VAQ-1", "body": "In a session."}); res.IsError {
		t.Fatal(text)
	}
	if m := newestMeta(t, e, tok); m["session"] != "builder" || m["surface"] != "mcp" {
		t.Fatalf("meta %v", m)
	}
	res, text = mcpCall(t, cs, "list_sessions", nil)
	if res.IsError || !strings.Contains(text, `"builder"`) || !strings.Contains(text, `"current": true`) {
		t.Fatalf("%s", text)
	}

	// Run Y final review: a claim in a session that shares its branch warns.
	place := map[string]any{"harness_pid": 41, "worktree": "/src/v", "repo_root": "/src/v", "branch": "main"}
	mine := startAs(t, e, tok, "builder", place).Session
	startAs(t, e, tok, "codex", map[string]any{"harness_pid": 42, "worktree": "/src/v-2", "repo_root": "/src/v", "branch": "main"})
	in := mcpConnectInSession(t, e, tok, "builder", mine.ID)
	res, text = mcpCall(t, in, "claim_ticket", map[string]any{"key": "VAQ-1"})
	if res.IsError || !strings.Contains(text, "codex also works on branch main in /src/v-2 (coordinating, no claims); ask the owner whether to continue, quoting this.") {
		t.Fatalf("%s", text)
	}

	// Another agent's session id attaches nothing, so set_doing is refused.
	other := mcpConnectInSession(t, e, tok, "codex", s.ID)
	res, text = mcpCall(t, other, "set_doing", map[string]any{"doing": "x"})
	if !res.IsError || !strings.Contains(text, "This call isn't in a session; run it through vaquero mcp.") {
		t.Fatalf("%v %s", res.IsError, text)
	}
}
