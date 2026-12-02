package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/mcpserver"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// headers adds a bearer token and, when set, Vaquero-Agent to each request.
type headers struct{ token, agent string }

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if h.token != "" {
		r.Header.Set("Authorization", "Bearer "+h.token)
	}
	if h.agent != "" {
		r.Header.Set("Vaquero-Agent", h.agent)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func mcpConnect(t *testing.T, e *webtest.Env, token, agent string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: e.Server.URL + "/mcp", HTTPClient: &http.Client{Transport: headers{token, agent}},
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// mcpCall calls a tool and returns its result and its one text content.
func mcpCall(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, string) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d contents", name, len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s: content %T", name, res.Content[0])
	}
	return res, tc.Text
}

var frozenTools = []string{
	"answer_decision", "ask_decision", "bulk_update", "claim_ticket", "create_comment", "create_reference", "create_run", "create_ticket", "delete_reference", "get_brief", "get_me", "get_plan", "get_run", "get_ticket",
	"go_decision", "heartbeat", "link_tickets", "list_audits", "list_commits", "list_criteria", "list_decisions", "list_projects", "list_runs", "list_sessions", "list_statuses", "list_tags", "list_tickets", "list_trail", "list_work_log", "log_work", "move_ticket", "read_file", "ready_tickets", "recent_activity", "record_audit", "save_brief", "save_plan",
	"search", "set_doing", "unclaim_ticket", "unlink_tickets", "update_criterion", "update_run", "update_ticket", "wait", "where_stopped", "withdraw_decision",
}

func TestMCPWithdrawDecision(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "ask_decision", map[string]any{"project": "VAQ", "kind": "question", "question": "Which way?",
		"options": []map[string]string{{"label": "Left"}, {"label": "Right"}}})
	if res.IsError {
		t.Fatalf("ask: %s", text)
	}
	var asked struct{ ID string }
	if err := json.Unmarshal([]byte(text), &asked); err != nil || asked.ID == "" {
		t.Fatalf("%v %s", err, text)
	}
	res, text = mcpCall(t, cs, "withdraw_decision", map[string]any{"id": asked.ID})
	if res.IsError {
		t.Fatalf("withdraw: %s", text)
	}
	var got struct {
		State   string `json:"state"`
		AskedBy string `json:"asked_by"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil || got.State != "withdrawn" || got.AskedBy != "builder" {
		t.Fatalf("%v %s", err, text)
	}
	var who string
	if err := e.Deps.RDB.QueryRowContext(bg, `SELECT a.name FROM events ev JOIN actors a ON a.id = ev.actor_id WHERE ev.kind = 'decision.withdrawn' ORDER BY ev.seq DESC LIMIT 1`).Scan(&who); err != nil || who != "builder" {
		t.Fatalf("withdrawn by %q: %v", who, err)
	}

	// A question the owner asked: another agent's withdrawal is core's refusal.
	p, err := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := e.Deps.Core.AskDecision(bg, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Owner asks",
		Options: []core.Option{{Label: "Yes"}, {Label: "No"}}})
	if err != nil {
		t.Fatal(err)
	}
	res, text = mcpCall(t, cs, "withdraw_decision", map[string]any{"id": owner.ID})
	if !res.IsError || !strings.Contains(text, "Only who asked, or the owner, can withdraw a decision.") {
		t.Fatalf("refusal: %v %s", res.IsError, text)
	}
}

func TestMCPToolList(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "")
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || tool.InputSchema == nil {
			t.Errorf("%s: no description or schema", tool.Name)
		}
		// A tool's caller sees the answer's body, never its headers.
		if strings.Contains(tool.Description, "Vaquero-") {
			t.Errorf("%s: its description names a header", tool.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, frozenTools) {
		t.Fatalf("tools changed:\n got %v\nwant %v", names, frozenTools)
	}
	if !slices.Equal(mcpserver.ToolNames(), frozenTools) {
		t.Fatalf("ToolNames: %v", mcpserver.ToolNames())
	}
	if init := cs.InitializeResult(); !strings.Contains(init.Instructions, "claim_ticket") {
		t.Fatalf("instructions: %q", init.Instructions)
	}
}

func TestMCPClaimLoop(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	_, text := mcpCall(t, cs, "ready_tickets", map[string]any{"project": "VAQ"})
	if !strings.Contains(text, `"key": "VAQ-1"`) {
		t.Fatalf("ready: %s", text)
	}
	res, text := mcpCall(t, cs, "claim_ticket", map[string]any{"key": "VAQ-1", "lease_minutes": 30})
	if res.IsError || !strings.Contains(text, `"claimed_by": "builder"`) {
		t.Fatalf("claim: %s", text)
	}
	if res, text := mcpCall(t, cs, "create_comment", map[string]any{"key": "vaq-1", "body": "Working on it."}); res.IsError {
		t.Fatalf("comment: %s", text)
	}
	if res, text := mcpCall(t, cs, "heartbeat", map[string]any{"key": "VAQ-1"}); res.IsError {
		t.Fatalf("heartbeat: %s", text)
	}
	if res, text := mcpCall(t, cs, "unclaim_ticket", map[string]any{"key": "VAQ-1"}); res.IsError || strings.Contains(text, "claimed_by") {
		t.Fatalf("release: %s", text)
	}
	_, text = mcpCall(t, cs, "get_ticket", map[string]any{"key": "VAQ-1"})
	var tk struct {
		Comments []struct{ Author, Body string }
	}
	if err := json.Unmarshal([]byte(text), &tk); err != nil || len(tk.Comments) != 1 || tk.Comments[0].Author != "builder" {
		t.Fatalf("%v %s", err, text)
	}
}

// Review Focus 4.
func TestMCPRefusals(t *testing.T) {
	e, tok := agentEnv(t)
	post := func(token, body string) (int, string) {
		req, _ := http.NewRequest("POST", e.Server.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b strings.Builder
		_, _ = io.Copy(&b, res.Body)
		return res.StatusCode, b.String()
	}
	if code, body := post("", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); code != 401 || !strings.Contains(body, "unauthorized") {
		t.Errorf("no token: %d %s", code, body)
	}
	if code, body := post(tok, `[{"jsonrpc":"2.0","id":1,"method":"tools/list"}]`); code != 400 || !strings.Contains(body, "one request at a time") {
		t.Errorf("batch: %d %s", code, body)
	}
	if code, _ := post(tok, ``); code != 400 {
		t.Errorf("empty: %d", code)
	}
	req, _ := http.NewRequest("GET", e.Server.URL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 405 {
		t.Errorf("GET: %v %v", res.StatusCode, err)
	}

	cs := mcpConnect(t, e, tok, "builder")
	if _, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "drop_tables", Arguments: map[string]any{}}); err == nil {
		t.Error("unknown tool accepted")
	}
	for name, args := range map[string]map[string]any{
		"missing key":   {},
		"wrong type":    {"key": 12},
		"unknown field": {"key": "VAQ-1", "nope": true},
	} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_ticket", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("%s: accepted", name)
		}
	}
	if res, text := mcpCall(t, cs, "get_ticket", map[string]any{"key": "VAQ-99"}); !res.IsError || text != "No ticket VAQ-99." {
		t.Errorf("not found: %v %q", res.IsError, text)
	}
	mcpCall(t, cs, "claim_ticket", map[string]any{"key": "VAQ-1"})
	other := mcpConnect(t, e, tok, "reviewer")
	if res, text := mcpCall(t, other, "claim_ticket", map[string]any{"key": "VAQ-1"}); !res.IsError || !strings.Contains(text, "VAQ-1 is claimed by builder until") {
		t.Errorf("core refusal: %v %q", res.IsError, text)
	}
	if res, text := mcpCall(t, cs, "update_ticket", map[string]any{"key": "VAQ-1", "title": "x", "version": 1}); !res.IsError || !strings.Contains(text, "changed since you read it") {
		t.Errorf("conflict: %v %q", res.IsError, text)
	}
}

// Each tool answers with the REST body for the same request.
func TestMCPToolsMatchTheAPI(t *testing.T) {
	e, tok := agentEnv(t)
	p, _ := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "Second board ticket", Tags: []string{"ui"},
		Body: "## Acceptance criteria\n\n- Shows the board\n"}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	cs := mcpConnect(t, e, tok, "")
	for _, tc := range []struct {
		tool string
		args map[string]any
		path string
	}{
		{"list_projects", nil, "/api/v1/projects"},
		{"list_tickets", map[string]any{"project": "VAQ", "tag": "ui"}, "/api/v1/projects/VAQ/tickets?tag=ui"},
		{"list_tickets", map[string]any{"project": "VAQ", "open": true, "limit": 1}, "/api/v1/projects/VAQ/tickets?limit=1&open=1"},
		{"get_ticket", map[string]any{"key": "VAQ-2"}, "/api/v1/tickets/VAQ-2"},
		{"ready_tickets", map[string]any{}, "/api/v1/ready"},
		{"search", map[string]any{"query": "board"}, "/api/v1/search?q=board"},
		{"recent_activity", map[string]any{"newest": 3}, "/api/v1/events?newest=3"},
		{"recent_activity", map[string]any{"project": "VAQ", "who": "agents", "kind": []string{"comments", "tickets"}, "ticket": "VAQ-2", "from": "2026-11-01", "to": "2026-11-30", "before": 99},
			"/api/v1/events?before=99&from=2026-11-01&kind=comments&kind=tickets&project=VAQ&ticket=VAQ-2&to=2026-11-30&who=agents"},
		{"list_sessions", map[string]any{"all": true}, "/api/v1/sessions?all=1"},
		{"list_work_log", map[string]any{"key": "VAQ-2", "limit": 5}, "/api/v1/tickets/VAQ-2/work-log?limit=5"},
		{"list_criteria", map[string]any{"ticket": "VAQ-2"}, "/api/v1/tickets/VAQ-2/criteria"},
		{"list_trail", map[string]any{"project": "VAQ"}, "/api/v1/projects/VAQ/trail"},
		{"list_trail", map[string]any{"project": "VAQ", "kind": "assumed", "limit": 5}, "/api/v1/projects/VAQ/trail?kind=assumed&limit=5"},
		{"where_stopped", map[string]any{"project": "VAQ"}, "/api/v1/projects/VAQ/stopped"},
	} {
		res, text := mcpCall(t, cs, tc.tool, tc.args)
		if res.IsError {
			t.Errorf("%s: %s", tc.tool, text)
			continue
		}
		if want := c.API("GET", tc.path, tok, nil).Body; text != want {
			t.Errorf("%s:\n got %s\nwant %s", tc.tool, text, want)
		}
		checkStructured(t, tc.tool, res, text)
	}
}

// checkStructured holds a result to the MCP schema: structuredContent is a
// JSON object (VAQ-95: a bare list failed in strict clients). It is the REST
// body, or {"items": body} when the body is a list.
func checkStructured(t *testing.T, tool string, res *mcp.CallToolResult, text string) {
	t.Helper()
	if res.StructuredContent == nil {
		t.Errorf("%s: no structured content", tool)
		return
	}
	got, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Errorf("%s: structured content is not an object: %.80s", tool, got)
		return
	}
	want := text
	if strings.HasPrefix(strings.TrimSpace(text), "[") {
		want = `{"items":` + text + `}`
	}
	var a, b any
	_ = json.Unmarshal(got, &a)
	if err := json.Unmarshal([]byte(want), &b); err != nil || !reflect.DeepEqual(a, b) {
		t.Errorf("%s: structured content %.120s, want %.120s", tool, got, want)
	}
}

// get_ticket shows a ticket's attachments, with no tool of their own.
func TestMCPGetTicketListsAttachments(t *testing.T) {
	e, tok := agentEnv(t)
	if r := e.Client().UploadAs("/api/v1/tickets/VAQ-1/attachments", tok, "shot.png", "", pngBytes); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "get_ticket", map[string]any{"key": "VAQ-1"})
	var tk struct {
		Attachments []struct {
			Name        string
			ContentType string `json:"content_type"`
			URL         string
			Size        int64
		}
	}
	if err := json.Unmarshal([]byte(text), &tk); err != nil || res.IsError || len(tk.Attachments) != 1 ||
		tk.Attachments[0].Name != "shot.png" || tk.Attachments[0].ContentType != "image/png" ||
		!strings.HasPrefix(tk.Attachments[0].URL, "/attachments/") || tk.Attachments[0].Size != int64(len(pngBytes)) {
		t.Fatalf("%v %s", err, text)
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "get_ticket" && !strings.Contains(tool.Description, "attachments") {
			t.Errorf("get_ticket description: %q", tool.Description)
		}
	}
}

// VAQ-100: a tool refusal carries the field messages, so an agent sees
// which names were wrong, not only the generic sentence.
func TestMCPToolErrorCarriesFields(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "create_ticket", map[string]any{"project": "VAQ", "title": "x", "status": "Nope", "milestone": "Never"})
	if !res.IsError || !strings.Contains(text, "No status Nope in VAQ.") || !strings.Contains(text, "No milestone Never in VAQ.") {
		t.Fatalf("%v %q", res.IsError, text)
	}
	res, text = mcpCall(t, cs, "create_ticket", map[string]any{"project": "VAQ", "title": "x", "milestone": "Never"})
	if !res.IsError || text != "No milestone Never in VAQ." {
		t.Fatalf("%v %q", res.IsError, text)
	}
}

func TestMCPReferences(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "create_reference", map[string]any{"key": "VAQ-1", "kind": "design", "target": "https://example.com/d", "label": "Mock"})
	var ref struct{ ID, Kind, Target, Label string }
	if err := json.Unmarshal([]byte(text), &ref); res.IsError || err != nil || ref.ID == "" || ref.Label != "Mock" {
		t.Fatalf("add: %v %s", err, text)
	}
	if res, text := mcpCall(t, cs, "create_reference", map[string]any{"key": "VAQ-1", "kind": "spec", "target": "javascript:x"}); !res.IsError || !strings.Contains(text, "Use a repo path or an http or https URL.") {
		t.Fatalf("refused: %s", text)
	}
	_, text = mcpCall(t, cs, "get_ticket", map[string]any{"key": "VAQ-1"})
	if !strings.Contains(text, `"references"`) || !strings.Contains(text, ref.ID) {
		t.Fatalf("get_ticket: %s", text)
	}
	if res, text := mcpCall(t, cs, "delete_reference", map[string]any{"key": "VAQ-1", "id": ref.ID}); res.IsError || !strings.Contains(text, `"ok"`) {
		t.Fatalf("remove: %s", text)
	}
	if res, _ := mcpCall(t, cs, "delete_reference", map[string]any{"key": "VAQ-1", "id": ref.ID}); !res.IsError {
		t.Fatal("removed twice")
	}
}

func TestMCPReadsAndUnlink(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, mustProjectID(t, e, "VAQ"), core.TicketInput{Title: "Second", Tags: []string{"ui"}}); err != nil {
		t.Fatal(err)
	}
	if res, text := mcpCall(t, cs, "list_tags", map[string]any{"project": "VAQ"}); res.IsError || !strings.Contains(text, `"ui"`) {
		t.Fatalf("list_tags: %s", text)
	}
	if res, text := mcpCall(t, cs, "list_statuses", map[string]any{"project": "VAQ"}); res.IsError || !strings.Contains(text, "Todo") {
		t.Fatalf("list_statuses: %s", text)
	}
	if res, text := mcpCall(t, cs, "get_me", map[string]any{}); res.IsError || !strings.Contains(text, "builder") {
		t.Fatalf("get_me: %s", text)
	}
	if res, text := mcpCall(t, cs, "list_commits", map[string]any{"key": "VAQ-1"}); !res.IsError || !strings.Contains(text, "No repository set") {
		t.Fatalf("list_commits: %v %s", res.IsError, text)
	}
	// Like every other ticket tool, it takes key, not ticket.
	if res, text := mcpCall(t, cs, "list_commits", map[string]any{"ticket": "VAQ-1"}); !res.IsError || strings.Contains(text, "No repository set") {
		t.Fatalf("list_commits with ticket: %v %s", res.IsError, text)
	}
	if res, text := mcpCall(t, cs, "link_tickets", map[string]any{"key": "VAQ-1", "kind": "relates", "to": "VAQ-2"}); res.IsError {
		t.Fatalf("link: %s", text)
	}
	_, text := mcpCall(t, cs, "get_ticket", map[string]any{"key": "VAQ-1"})
	var tk struct{ Links []struct{ ID string } }
	if err := json.Unmarshal([]byte(text), &tk); err != nil || len(tk.Links) != 1 || tk.Links[0].ID == "" {
		t.Fatalf("links: %v %s", err, text)
	}
	if res, text := mcpCall(t, cs, "unlink_tickets", map[string]any{"link_id": tk.Links[0].ID}); res.IsError || !strings.Contains(text, `"ok"`) {
		t.Fatalf("unlink: %s", text)
	}
	if res, _ := mcpCall(t, cs, "unlink_tickets", map[string]any{"link_id": tk.Links[0].ID}); !res.IsError {
		t.Fatal("unlinked twice")
	}
}

func mustProjectID(t *testing.T, e *webtest.Env, key string) string {
	t.Helper()
	ps, err := e.Deps.R.ListProjects(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Key == key {
			return p.ID
		}
	}
	t.Fatal("no project")
	return ""
}

// VAQ-182: log_work stores one entry as the bridge's agent; list_work_log
// reads it back.
func TestMCPLogWork(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "log_work", map[string]any{"key": "VAQ-1", "body": "Traced the bug."})
	if res.IsError || !strings.Contains(text, `"author": "builder"`) {
		t.Fatalf("log_work: %v %s", res.IsError, text)
	}
	res, text = mcpCall(t, cs, "list_work_log", map[string]any{"key": "VAQ-1"})
	if res.IsError || !strings.Contains(text, "Traced the bug.") || strings.Count(text, `"body"`) != 1 {
		t.Fatalf("list_work_log: %v %s", res.IsError, text)
	}
	res, text = mcpCall(t, cs, "log_work", map[string]any{"key": "VAQ-1", "body": " "})
	if !res.IsError || !strings.Contains(text, "Write what was done.") {
		t.Fatalf("blank: %v %s", res.IsError, text)
	}
	// VAQ-346: next true writes the ticket's next line.
	res, text = mcpCall(t, cs, "log_work", map[string]any{"key": "VAQ-1", "body": "Fix the test next.", "next": true})
	if res.IsError || !strings.Contains(text, `"next": true`) {
		t.Fatalf("log_work next: %v %s", res.IsError, text)
	}
	res, text = mcpCall(t, cs, "list_work_log", map[string]any{"key": "VAQ-1"})
	if res.IsError || strings.Count(text, `"next": true`) != 1 || strings.Count(text, `"body"`) != 2 {
		t.Fatalf("list_work_log: %v %s", res.IsError, text)
	}
}

// VAQ-105: record_audit posts the body as the bridge's agent, and list_audits
// passes kind and limit.
func TestMCPAudits(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "record_audit", map[string]any{"project": "VAQ", "kind": "docs", "commit": "abcdef1", "note": "read it all", "tickets": []string{"VAQ-1"}})
	if res.IsError || !strings.Contains(text, `"by": "builder"`) || !strings.Contains(text, `"VAQ-1"`) || !strings.Contains(text, `"kind": "docs"`) {
		t.Fatalf("record: %v %s", res.IsError, text)
	}
	mcpCall(t, cs, "record_audit", map[string]any{"project": "VAQ", "kind": "docs", "note": "second"})
	res, text = mcpCall(t, cs, "list_audits", map[string]any{"project": "VAQ", "kind": "docs", "limit": 1})
	if res.IsError || !strings.Contains(text, `"days_since": 0`) || !strings.Contains(text, `"history"`) {
		t.Fatalf("list: %v %s", res.IsError, text)
	}
	if strings.Count(text, `"note": "second"`) < 1 || strings.Contains(text, `"note": "read it all"`) {
		t.Fatalf("limit: %s", text)
	}
	res, text = mcpCall(t, cs, "record_audit", map[string]any{"project": "VAQ", "kind": "lint"})
	if !res.IsError || !strings.Contains(text, "Choose an audit kind: qa, hygiene, continuity or docs.") {
		t.Fatalf("refusal: %v %s", res.IsError, text)
	}
}

// mcpInitialize posts an initialize request to e's /mcp with host as Host.
func mcpInitialize(t *testing.T, e *webtest.Env, host, token string) (int, string) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.Server.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestMCPOnPublicHost: behind a tunnel the request reaches the server on
// loopback with the public Host; hosted mode answers it, local mode still
// refuses a foreign Host.
func TestMCPOnPublicHost(t *testing.T) {
	h := webtest.NewHosted(t, "https://vq.example.com")
	code, body := mcpInitialize(t, h, "vq.example.com", h.Token(t))
	if code != http.StatusOK || !strings.Contains(body, `"result"`) {
		t.Fatalf("hosted public host: %d %s", code, body)
	}
	l := webtest.New(t)
	if code, body := mcpInitialize(t, l, "evil.example", l.Token(t)); code != http.StatusForbidden {
		t.Fatalf("local foreign host: %d %s", code, body)
	}
}

// VAQ-345: ask_decision takes basis and source; list_trail lists them.
func TestMCPAssumptionAndTrail(t *testing.T) {
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	res, text := mcpCall(t, cs, "ask_decision", map[string]any{"project": "VAQ", "kind": "question", "question": "Assumed: SQLite.",
		"basis": "assumed", "source": "brief rev 1"})
	if res.IsError || !strings.Contains(text, `"basis": "assumed"`) || !strings.Contains(text, `"source": "brief rev 1"`) {
		t.Fatalf("ask: %s", text)
	}
	res, text = mcpCall(t, cs, "ask_decision", map[string]any{"project": "VAQ", "kind": "ruling", "question": "Licence?",
		"basis": "found", "source": "LICENSE", "answer": "Apache 2.0"})
	if res.IsError || !strings.Contains(text, `"basis": "found"`) {
		t.Fatalf("rule: %s", text)
	}
	if res, text = mcpCall(t, cs, "ask_decision", map[string]any{"project": "VAQ", "kind": "question", "question": "Q?", "basis": "found", "source": "x"}); !res.IsError || !strings.Contains(text, "Only a ruling is recorded as found.") {
		t.Fatalf("refusal: %s", text)
	}
	res, text = mcpCall(t, cs, "list_trail", map[string]any{"project": "VAQ"})
	if res.IsError || !strings.Contains(text, `"kind": "assumed"`) || !strings.Contains(text, `"kind": "decided"`) {
		t.Fatalf("trail: %s", text)
	}
	checkStructured(t, "list_trail", res, text)
}
