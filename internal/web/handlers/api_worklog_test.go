package handlers_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
)

type workLogAnswer struct {
	Entries []api.WorkLogEntry `json:"entries"`
}

// VAQ-182: entries are posted as the acting actor, listed newest first
// under the ticket's key now, and a blank one is a 422.
func TestAPIWorkLog(t *testing.T) {
	e, tok := agentEnv(t)
	owner := e.Client()
	bot := e.Client()
	bot.Agent = "builder"

	r := bot.API("POST", "/api/v1/tickets/VAQ-1/work-log", tok, map[string]string{"body": "Read the code."})
	var one api.WorkLogEntry
	decode(t, r.Body, &one)
	if r.Status != 201 || one.ID == "" || one.Author != "builder" || one.Body != "Read the code." || one.Ticket != "VAQ-1" || one.At == "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := owner.API("POST", "/api/v1/tickets/VAQ-1/work-log", tok, map[string]string{"body": "Second."}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	var got workLogAnswer
	decode(t, owner.API("GET", "/api/v1/tickets/VAQ-1/work-log", tok, nil).Body, &got)
	if len(got.Entries) != 2 || got.Entries[0].Body != "Second." || got.Entries[1].Body != "Read the code." || got.Entries[1].Author != "builder" {
		t.Fatalf("%+v", got)
	}
	decode(t, owner.API("GET", "/api/v1/tickets/VAQ-1/work-log?limit=1", tok, nil).Body, &got)
	if len(got.Entries) != 1 || got.Entries[0].Body != "Second." {
		t.Fatalf("limit: %+v", got)
	}

	// An old key lists under the key now.
	other, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	tk, _, err := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.MoveTicketToProject(bg, e.Deps.Actor.ID, tk.ID, other.ID, 0); err != nil {
		t.Fatal(err)
	}
	decode(t, owner.API("GET", "/api/v1/tickets/VAQ-1/work-log", tok, nil).Body, &got)
	if len(got.Entries) != 2 || got.Entries[0].Ticket != "OTH-1" {
		t.Fatalf("old key: %+v", got)
	}

	// Blank, too long, unknown and a bad limit.
	r = owner.API("POST", "/api/v1/tickets/OTH-1/work-log", tok, map[string]string{"body": "  "})
	var fail apiErrBody
	decode(t, r.Body, &fail)
	if r.Status != 422 || fail.Error.Fields["body"] != "Write what was done." {
		t.Fatalf("blank: %d %s", r.Status, r.Body)
	}
	r = owner.API("POST", "/api/v1/tickets/OTH-1/work-log", tok, map[string]string{"body": strings.Repeat("x", 4001)})
	if r.Status != 422 || !strings.Contains(r.Body, "Keep an entry under 4,000 characters.") {
		t.Fatalf("long: %d %s", r.Status, r.Body)
	}
	if r := owner.API("POST", "/api/v1/tickets/VAQ-99/work-log", tok, map[string]string{"body": "x"}); r.Status != 404 {
		t.Fatalf("unknown: %d", r.Status)
	}
	if r := owner.API("GET", "/api/v1/tickets/OTH-1/work-log?limit=999", tok, nil); r.Status != 200 {
		t.Fatalf("big limit: %d %s", r.Status, r.Body)
	}
}

// An entry on a ticket someone else claims goes through and warns, like a
// comment; a ticket with no entries lists an empty array.
func TestAPIWorkLogWarnsAboutAnotherClaim(t *testing.T) {
	_, c, tok := warnEnv(t)
	var empty workLogAnswer
	r := c.API("GET", "/api/v1/tickets/VAQ-1/work-log", tok, nil)
	decode(t, r.Body, &empty)
	if r.Status != 200 || empty.Entries == nil || len(empty.Entries) != 0 {
		t.Fatalf("empty: %d %s", r.Status, r.Body)
	}
	r = c.API("POST", "/api/v1/tickets/VAQ-1/work-log", tok, map[string]string{"body": "Looked around."})
	var got api.WorkLogEntry
	decode(t, r.Body, &got)
	if r.Status != 201 || got.Warning != botWarning {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}
