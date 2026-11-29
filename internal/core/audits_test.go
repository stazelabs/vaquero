package core_test

import (
	"database/sql"
	"strconv"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

func init() {
	ops = append(ops, coreOp{"RecordAudit",
		func(c *core.Core, f fixture) error {
			_, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "hygiene", Tickets: []string{"VAQ-1"}})
			return err
		},
		func(c *core.Core, f fixture) error {
			_, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "lint"})
			return err
		}})
}

// VAQ-105, AC-R3: what RecordAudit takes and refuses.
func TestRecordAudit(t *testing.T) {
	c, d, f := newFixture(t)
	hex64 := strings.Repeat("a", 64)
	moved, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "Will move"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.MoveTicketToProject(bg, f.Owner.ID, moved.ID, f.Other.ID, moved.Version); err != nil {
		t.Fatal(err)
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = "VAQ-" + strconv.Itoa(i+1)
	}
	for _, tc := range []struct {
		name  string
		in    core.AuditInput
		field string // "" accepted
		want  string
	}{
		{"qa", core.AuditInput{Kind: "qa"}, "", ""},
		{"any case", core.AuditInput{Kind: " Continuity "}, "", ""},
		{"docs", core.AuditInput{Kind: "DOCS"}, "", ""},
		{"unknown kind", core.AuditInput{Kind: "lint"}, "kind", "Choose an audit kind: qa, hygiene, continuity or docs."},
		{"no kind", core.AuditInput{}, "kind", "Choose an audit kind: qa, hygiene, continuity or docs."},
		{"commit 7", core.AuditInput{Kind: "qa", Commit: "ABCDEF1"}, "", ""},
		{"commit 64", core.AuditInput{Kind: "qa", Commit: strings.ToUpper(hex64)}, "", ""},
		{"commit 6", core.AuditInput{Kind: "qa", Commit: "abcdef"}, "commit", "A commit is 7 to 64 hexadecimal characters."},
		{"commit 65", core.AuditInput{Kind: "qa", Commit: hex64 + "a"}, "commit", "A commit is 7 to 64 hexadecimal characters."},
		{"commit not hex", core.AuditInput{Kind: "qa", Commit: "xyz1234"}, "commit", "A commit is 7 to 64 hexadecimal characters."},
		{"note 500", core.AuditInput{Kind: "qa", Note: strings.Repeat("é", 500)}, "", ""},
		{"note 501", core.AuditInput{Kind: "qa", Note: strings.Repeat("x", 501)}, "note", "Keep the note under 500 characters."},
		{"note control", core.AuditInput{Kind: "qa", Note: "a\x00b"}, "note", "Remove the hidden control characters."},
		{"other project's ticket", core.AuditInput{Kind: "qa", Tickets: []string{"OTH-1"}}, "tickets", "OTH-1 isn't in VAQ."},
		{"unknown ticket", core.AuditInput{Kind: "qa", Tickets: []string{"VAQ-999"}}, "tickets", "No ticket VAQ-999."},
		{"blank ticket skipped", core.AuditInput{Kind: "qa", Tickets: []string{"  ", ""}}, "", ""},
		{"hostile key", core.AuditInput{Kind: "qa", Tickets: []string{"a\tb\x1b[31m" + strings.Repeat("z", 500)}}, "tickets", "No ticket ab[31m" + strings.Repeat("z", 34) + "."},
		{"not a key", core.AuditInput{Kind: "qa", Tickets: []string{"nope"}}, "tickets", "No ticket nope."},
		{"101 tickets", core.AuditInput{Kind: "qa", Tickets: many}, "tickets", "An audit lists at most 100 tickets."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, tc.in)
			if tc.field != "" {
				fieldErr(t, err, tc.field, tc.want)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if a.ProjectID != f.Project.ID || a.ActorID != f.Owner.ID || a.At == "" {
				t.Fatalf("%+v", a)
			}
		})
	}

	t.Run("stored", func(t *testing.T) {
		a, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "Hygiene", Commit: "ABCDEF1234", Note: " café \n"})
		if err != nil {
			t.Fatal(err)
		}
		if a.Kind != "hygiene" || a.CommitSha != "abcdef1234" || a.Note != "café" {
			t.Fatalf("%+v", a)
		}
	})

	t.Run("tickets by old key, once, in order", func(t *testing.T) {
		// moved is OTH's now; its old key VAQ-3 is not in VAQ any more.
		if _, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "docs", Tickets: []string{"VAQ-3"}}); err == nil {
			t.Fatal("a ticket that moved away was taken")
		}
		a, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "docs", Tickets: []string{"vaq-2", "VAQ-1", "VAQ-002", "VAQ-1"}})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := d.RQ.ListAuditTicketKeys(bg, []string{a.ID})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, r.ProjectKey+"-"+strconv.FormatInt(r.Number, 10))
		}
		if strings.Join(got, ",") != "VAQ-2,VAQ-1" {
			t.Fatalf("%v", got)
		}
	})

	t.Run("an old key", func(t *testing.T) {
		// Moving T2 to OTH and back is a new number; use the old key of a ticket
		// that moved within... a ticket's old key resolves to the ticket, which
		// must then be in this project now.
		back, err := c.CreateTicket(bg, f.Owner.ID, f.Other.ID, core.TicketInput{Title: "Round"})
		if err != nil {
			t.Fatal(err)
		}
		oldKey := "OTH-" + strconv.FormatInt(back.Number, 10)
		moved, err := c.MoveTicketToProject(bg, f.Owner.ID, back.ID, f.Project.ID, back.Version)
		if err != nil {
			t.Fatal(err)
		}
		a, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "qa", Tickets: []string{oldKey}})
		if err != nil {
			t.Fatal(err)
		}
		rows, _ := d.RQ.ListAuditTicketKeys(bg, []string{a.ID})
		if len(rows) != 1 || rows[0].Number != moved.Number {
			t.Fatalf("%+v want number %d", rows, moved.Number)
		}
	})

	t.Run("an agent may record", func(t *testing.T) {
		agent, err := c.EnsureAgent(bg, f.Owner.ID, "claude")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.RecordAudit(bg, agent.ID, f.Project.ID, core.AuditInput{Kind: "qa"}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("archived project", func(t *testing.T) {
		if err := c.SetProjectArchived(bg, f.Owner.ID, f.Other.ID, true); err != nil {
			t.Fatal(err)
		}
		_, err := c.RecordAudit(bg, f.Owner.ID, f.Other.ID, core.AuditInput{Kind: "qa"})
		fieldErr(t, err, "project", "Restore this project to add tickets.")
	})

	t.Run("unknown project", func(t *testing.T) {
		if _, err := c.RecordAudit(bg, f.Owner.ID, "nope", core.AuditInput{Kind: "qa"}); err == nil {
			t.Fatal("accepted")
		}
	})
}

// AC-R7: one project event, the payload, the origin as meta, and each filed
// ticket's history shows it once.
func TestRecordAuditEvent(t *testing.T) {
	c, d, f := newFixture(t)
	ctx := core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP, Harness: "claude-code", Model: "opus"})
	before := eventCount(t, d)
	a, err := c.RecordAudit(ctx, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "QA", Commit: "ABCDEF1", Tickets: []string{"VAQ-2", "VAQ-1", "VAQ-2"}})
	if err != nil {
		t.Fatal(err)
	}
	if eventCount(t, d) != before+1 || lastKind(t, c) != core.EvAuditRecorded {
		t.Fatalf("events %d, last %s", eventCount(t, d)-before, lastKind(t, c))
	}
	var project, ticket sql.NullString
	var meta string
	if err := c.DB.QueryRow(`SELECT project_id, ticket_id, meta FROM events ORDER BY seq DESC LIMIT 1`).Scan(&project, &ticket, &meta); err != nil {
		t.Fatal(err)
	}
	if project.String != f.Project.ID || ticket.Valid || !strings.Contains(meta, `"harness":"claude-code"`) || !strings.Contains(meta, `"model":"opus"`) {
		t.Fatalf("project %v ticket %v meta %s", project, ticket, meta)
	}
	p := lastPayload(t, c)
	ids, _ := p["ticket_ids"].([]any)
	keys, _ := p["tickets"].([]any)
	if p["audit_id"] != a.ID || p["kind"] != "qa" || p["commit"] != "abcdef1" ||
		len(ids) != 2 || ids[0] != f.T2.ID || ids[1] != f.T1.ID ||
		len(keys) != 2 || keys[0] != "VAQ-2" || keys[1] != "VAQ-1" {
		t.Fatalf("payload %v", p)
	}
	for _, tk := range []string{f.T1.ID, f.T2.ID, f.O1.ID} {
		evs, err := d.RQ.ListTicketEvents(bg, sql.NullString{String: tk, Valid: true})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range evs {
			if e.Kind == core.EvAuditRecorded {
				n++
			}
		}
		if want := map[bool]int{true: 1, false: 0}[tk != f.O1.ID]; n != want {
			t.Errorf("ticket %s history has %d audit lines, want %d", tk, n, want)
		}
	}
	// No commit, no tickets: the payload leaves commit out and lists none.
	if _, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "docs"}); err != nil {
		t.Fatal(err)
	}
	p = lastPayload(t, c)
	if _, ok := p["commit"]; ok || p["ticket_ids"] == nil || p["tickets"] == nil {
		t.Fatalf("payload %v", p)
	}
}

// AC-R6: DeleteProject removes the project's audits and what they filed; a
// filed ticket that moved away keeps its row and shows under its new key.
func TestDeleteProjectRemovesAudits(t *testing.T) {
	c, d, f := newFixture(t)
	if _, err := c.RecordAudit(bg, f.Owner.ID, f.Project.ID, core.AuditInput{Kind: "qa", Tickets: []string{"VAQ-1", "VAQ-2"}}); err != nil {
		t.Fatal(err)
	}
	other, err := c.RecordAudit(bg, f.Owner.ID, f.Other.ID, core.AuditInput{Kind: "docs", Tickets: []string{"OTH-1"}})
	if err != nil {
		t.Fatal(err)
	}
	// T2 moves away: the audit still lists it, by its key now.
	t2, err := c.MoveTicketToProject(bg, f.Owner.ID, f.T2.ID, f.Other.ID, f.T2.Version)
	if err != nil {
		t.Fatal(err)
	}
	var vaqAudit string
	if err := c.DB.QueryRow(`SELECT id FROM audits WHERE project_id = ?`, f.Project.ID).Scan(&vaqAudit); err != nil {
		t.Fatal(err)
	}
	rows, err := d.RQ.ListAuditTicketKeys(bg, []string{vaqAudit})
	if err != nil || len(rows) != 2 || rows[1].ProjectKey != "OTH" || rows[1].Number != t2.Number {
		t.Fatalf("%+v %v", rows, err)
	}
	if err := c.DeleteProject(bg, f.Owner.ID, f.Project.ID, "VAQ"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM audits`); n != 1 {
		t.Fatalf("audits left: %d, want OTH's one", n)
	}
	if n := count(t, d, `SELECT count(*) FROM audit_tickets WHERE audit_id = ?`, other.ID); n != 1 {
		t.Fatalf("OTH's filed ticket rows: %d", n)
	}
	if n := count(t, d, `SELECT count(*) FROM audit_tickets WHERE audit_id = ?`, vaqAudit); n != 0 {
		t.Fatalf("deleted project's filed rows: %d", n)
	}
}
