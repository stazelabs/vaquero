package handlers_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/mcpserver"
)

// The wait tool holds at most mcpserver.WaitSeconds (45 s, under /mcp's
// 60 s write timeout), then answers not done with the note to call again;
// an answered decision comes back at once.
func TestMCPWaitBound(t *testing.T) {
	if mcpserver.WaitSeconds != 45 {
		t.Fatalf("the wait tool holds %d s", mcpserver.WaitSeconds)
	}
	old := mcpserver.WaitSeconds
	mcpserver.WaitSeconds = 1
	t.Cleanup(func() { mcpserver.WaitSeconds = old })
	e, tok := agentEnv(t)
	cs := mcpConnect(t, e, tok, "builder")
	q := askAs(t, e, tok, "builder", "Which way?")
	start := time.Now()
	res, text := mcpCall(t, cs, "wait", map[string]any{"decisions": []string{q.ID}})
	var a api.WaitAnswer
	if res.IsError || json.Unmarshal([]byte(text), &a) != nil || a.Done || a.Note != "Still open; call wait again." ||
		time.Since(start) < time.Second || time.Since(start) > 5*time.Second {
		t.Fatalf("%v %v %s", res.IsError, time.Since(start), text)
	}
	if r := e.Client().API("POST", "/api/v1/decisions/"+q.ID+"/answer", tok, map[string]any{"option": "Left"}); r.Status != 200 {
		t.Fatalf("answer: %d %s", r.Status, r.Body)
	}
	res, text = mcpCall(t, cs, "wait", map[string]any{"decisions": []string{q.ID}})
	if res.IsError || json.Unmarshal([]byte(text), &a) != nil || !a.Done || a.Decisions[0].Answer != "Left" {
		t.Fatalf("%s", text)
	}
	// for_me from now finds nothing new.
	res, text = mcpCall(t, cs, "wait", map[string]any{"for_me": true})
	if res.IsError || json.Unmarshal([]byte(text), &a) != nil || a.Done {
		t.Fatalf("%s", text)
	}
	res, text = mcpCall(t, cs, "wait", map[string]any{})
	if !res.IsError || text != "Say what to wait for: decision, ready or for_me." {
		t.Fatalf("%s", text)
	}
}
