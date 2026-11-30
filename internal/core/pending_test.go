package core_test

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/blobs"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
)

// AddPendingAttachment and DeleteStalePending are not in ops: they write
// no event (the owner, 2026-11-26), TestPendingWritesNoEvent.

// pending stores a pending file's row (the bytes are the caller's, as an
// upload stores them first) under draft in project, by by.
func pending(t *testing.T, c *core.Core, by, projectID, draft, name string) gen.PendingAttachment {
	t.Helper()
	id := idgen.New()
	p, err := c.AddPendingAttachment(bg, by, projectID, draft, core.AttachmentInput{
		ID: id, Name: name, ContentType: "image/png", Size: 3, BlobKey: blobs.AttachmentKey("inst", id),
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func pendingCount(t *testing.T, d dbtest.DB) int {
	t.Helper()
	var n int
	if err := d.R.QueryRow(`SELECT count(*) FROM pending_attachments`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// createdPayload is ticket tk's ticket.created payload.
func createdPayload(t *testing.T, d dbtest.DB, tk gen.Ticket) core.TicketCreatedPayload {
	t.Helper()
	var raw string
	if err := d.R.QueryRow(`SELECT payload FROM events WHERE kind = 'ticket.created' AND ticket_id = ?`, tk.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var p core.TicketCreatedPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func ticketAttachments(t *testing.T, d dbtest.DB, tk gen.Ticket) map[string]gen.ListTicketAttachmentsRow {
	t.Helper()
	rows, err := d.RQ.ListTicketAttachments(bg, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]gen.ListTicketAttachmentsRow{}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

// Two files under one draft: creating the ticket with that draft attaches
// both, also one the body no longer names, keeping each id, blob key and
// upload time; the pending rows go; the one ticket.created lists both and
// no attachment.added is written.
func TestPendingClaimedOnCreate(t *testing.T) {
	c, d, f := newFixture(t)
	draft := idgen.New()
	a := pending(t, c, f.Owner.ID, f.Project.ID, draft, "shot.png")
	c.Now = func() time.Time { return start.Add(time.Minute) }
	b := pending(t, c, f.Owner.ID, f.Project.ID, draft, "gone.png")
	c.Now = func() time.Time { return start.Add(2 * time.Minute) }
	before, _ := d.RQ.MaxEventSeq(bg)
	tk, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{
		Title: "With files", Body: "![shot.png](/attachments/" + a.ID + "/shot.png)", DraftID: draft,
	})
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := d.RQ.MaxEventSeq(bg); after != before+1 {
		t.Fatalf("events appended: %d", after-before)
	}
	var added int
	if err := d.R.QueryRow(`SELECT count(*) FROM events WHERE kind = 'attachment.added'`).Scan(&added); err != nil || added != 0 {
		t.Fatalf("attachment.added events: %d %v", added, err)
	}
	got := ticketAttachments(t, d, tk)
	for _, p := range []gen.PendingAttachment{a, b} {
		r, ok := got[p.ID]
		if !ok || r.BlobKey != p.BlobKey || r.Name != p.Name || r.CreatedAt != p.CreatedAt || r.UploadedBy != f.Owner.ID || r.Size != 3 || r.ContentType != "image/png" {
			t.Fatalf("%s: %+v (pending %+v)", p.Name, r, p)
		}
	}
	if len(got) != 2 {
		t.Fatalf("%d attachments", len(got))
	}
	if n := pendingCount(t, d); n != 0 {
		t.Fatalf("%d pending rows left", n)
	}
	pl := createdPayload(t, d, tk)
	want := []core.AttachmentRef{{ID: a.ID, Name: "shot.png"}, {ID: b.ID, Name: "gone.png"}}
	if pl.Title != "With files" || !slices.Equal(pl.Attachments, want) {
		t.Fatalf("payload %+v", pl)
	}
}

// A ticket created without a draft (or with a draft that has no files)
// writes the payload it wrote before: {"title"} alone.
func TestTicketCreatedPayloadUnchangedWithoutFiles(t *testing.T) {
	c, d, f := newFixture(t)
	for _, draft := range []string{"", idgen.New()} {
		tk, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "Plain", DraftID: draft})
		if err != nil {
			t.Fatal(err)
		}
		var raw string
		if err := d.R.QueryRow(`SELECT payload FROM events WHERE kind = 'ticket.created' AND ticket_id = ?`, tk.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if raw != `{"title":"Plain"}` {
			t.Fatalf("payload %s", raw)
		}
	}
}

// Review focus 4: two drafts, two tickets, each with only its own.
func TestTwoDraftsKeepApart(t *testing.T) {
	c, d, f := newFixture(t)
	d1, d2 := idgen.New(), idgen.New()
	a := pending(t, c, f.Owner.ID, f.Project.ID, d1, "one.png")
	b := pending(t, c, f.Owner.ID, f.Project.ID, d2, "two.png")
	t1, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "One", DraftID: d1})
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Collect(maps.Keys(ticketAttachments(t, d, t1))); !slices.Equal(got, []string{a.ID}) {
		t.Fatalf("first ticket %v", got)
	}
	if n := pendingCount(t, d); n != 1 {
		t.Fatalf("%d pending rows, want the other draft's", n)
	}
	t2, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "Two", DraftID: d2})
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Collect(maps.Keys(ticketAttachments(t, d, t2))); !slices.Equal(got, []string{b.ID}) {
		t.Fatalf("second ticket %v", got)
	}
	// The draft is used up: a third ticket naming it attaches nothing.
	t3, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "Three", DraftID: d1})
	if err != nil || len(ticketAttachments(t, d, t3)) != 0 {
		t.Fatalf("%v %v", err, ticketAttachments(t, d, t3))
	}
}

// Another actor's draft id attaches nothing, and is no error; nor does a
// draft from another project. The rows stay for their own ticket.
func TestPendingOtherActorNotClaimed(t *testing.T) {
	c, d, f := newFixture(t)
	agent, err := c.EnsureAgent(bg, f.Owner.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	draft := idgen.New()
	pending(t, c, f.Owner.ID, f.Project.ID, draft, "owner.png")
	tk, err := c.CreateTicket(bg, agent.ID, f.Project.ID, core.TicketInput{Title: "Agent's", DraftID: draft})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ticketAttachments(t, d, tk)); n != 0 {
		t.Fatalf("another actor claimed %d", n)
	}
	if pl := createdPayload(t, d, tk); pl.Attachments != nil {
		t.Fatalf("payload %+v", pl)
	}
	if n := pendingCount(t, d); n != 1 {
		t.Fatalf("%d pending rows", n)
	}
	other, err := c.CreateTicket(bg, f.Owner.ID, f.Other.ID, core.TicketInput{Title: "Elsewhere", DraftID: draft})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ticketAttachments(t, d, other)); n != 0 {
		t.Fatalf("another project claimed %d", n)
	}
	if n := pendingCount(t, d); n != 1 {
		t.Fatalf("%d pending rows", n)
	}
}

// ImportTicket takes no draft.
func TestImportTicketTakesNoDraft(t *testing.T) {
	c, d, f := newFixture(t)
	draft := idgen.New()
	pending(t, c, f.Owner.ID, f.Project.ID, draft, "x.png")
	tk, err := c.ImportTicket(bg, f.Owner.ID, f.Project.ID, 50, core.TicketInput{Title: "Imported", DraftID: draft})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ticketAttachments(t, d, tk)); n != 0 || pendingCount(t, d) != 1 {
		t.Fatalf("import claimed %d", n)
	}
}

// The pending rows' writes are event-free, like a heartbeat.
func TestPendingWritesNoEvent(t *testing.T) {
	c, d, f := newFixture(t)
	before, _ := d.RQ.MaxEventSeq(bg)
	pending(t, c, f.Owner.ID, f.Project.ID, idgen.New(), "a.png")
	if after, _ := d.RQ.MaxEventSeq(bg); after != before {
		t.Fatalf("AddPendingAttachment appended %d events", after-before)
	}
	c.Now = func() time.Time { return start.Add(core.PendingKeep + time.Minute) }
	keys, err := c.DeleteStalePending(bg, c.Now().Add(-core.PendingKeep))
	if err != nil || len(keys) != 1 {
		t.Fatalf("%v %v", keys, err)
	}
	if after, _ := d.RQ.MaxEventSeq(bg); after != before {
		t.Fatalf("DeleteStalePending appended %d events", after-before)
	}
}

// Each refusal writes nothing, settings included.
func TestPendingRefusals(t *testing.T) {
	c, d, f := newFixture(t)
	c.BlobStore = "sqlite"
	id := idgen.New()
	key := blobs.AttachmentKey("inst", id)
	ok := core.AttachmentInput{ID: id, Name: "a.png", ContentType: "image/png", Size: 3, BlobKey: key}
	archived, err := c.CreateProject(bg, f.Owner.ID, core.ProjectInput{Key: "ARC", Name: "Archived"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectArchived(bg, f.Owner.ID, archived.ID, true); err != nil {
		t.Fatal(err)
	}
	with := func(edit func(*core.AttachmentInput)) core.AttachmentInput {
		in := ok
		edit(&in)
		return in
	}
	for _, tc := range []struct {
		name           string
		project, draft string
		in             core.AttachmentInput
		field, msg     string
	}{
		{"empty", f.Project.ID, idgen.New(), with(func(in *core.AttachmentInput) { in.Size = 0 }), "file", "That file is empty."},
		{"too large", f.Project.ID, idgen.New(), with(func(in *core.AttachmentInput) { in.Size = core.MaxAttachment + 1 }), "file", "Files can be at most 10 MB."},
		{"no blob key", f.Project.ID, idgen.New(), with(func(in *core.AttachmentInput) { in.BlobKey = "" }), "file", "That file was not stored."},
		{"bad draft", f.Project.ID, "not-a-ulid", ok, "draft", "Reload the form and add the file again."},
		{"no draft", f.Project.ID, "", ok, "draft", "Reload the form and add the file again."},
		{"archived", archived.ID, idgen.New(), ok, "project", "Restore this project to add tickets."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := snapshot(t, d)
			_, err := c.AddPendingAttachment(bg, f.Owner.ID, tc.project, tc.draft, tc.in)
			if got := invalidMsg(err); got == "" || !strings.Contains(err.(*core.Invalid).Fields[tc.field], tc.msg) {
				t.Fatalf("%v", err)
			}
			if got := snapshot(t, d); !maps.Equal(got, snap) {
				t.Fatalf("refusal changed rows")
			}
			if n := pendingCount(t, d); n != 0 {
				t.Fatalf("%d pending rows", n)
			}
			if _, err := d.RQ.GetSetting(bg, "blob_store"); err == nil {
				t.Fatal("a refusal recorded blob_store")
			}
		})
	}
	if _, err := c.AddPendingAttachment(bg, f.Owner.ID, "no-such-project", idgen.New(), ok); err == nil {
		t.Fatal("an unknown project was accepted")
	}
}

// A pending file on a fresh instance records the backend and its location,
// as the first attachment does.
func TestPendingRecordsBlobStore(t *testing.T) {
	c, d, f := newFixture(t)
	c.BlobStore, c.BlobLocation = "dir", "/srv/attachments"
	pending(t, c, f.Owner.ID, f.Project.ID, idgen.New(), "a.png")
	store, err := d.RQ.GetSetting(bg, "blob_store")
	if err != nil || store.Value != "dir" {
		t.Fatalf("%+v %v", store, err)
	}
	loc, err := d.RQ.GetSetting(bg, "blob_location")
	if err != nil || loc.Value != "/srv/attachments" {
		t.Fatalf("%+v %v", loc, err)
	}
}

// Deleting a project deletes its pending rows (the bytes are the orphan
// pass's) and no other project's.
func TestDeleteProjectRemovesPending(t *testing.T) {
	c, d, f := newFixture(t)
	pending(t, c, f.Owner.ID, f.Project.ID, idgen.New(), "a.png")
	kept := pending(t, c, f.Owner.ID, f.Other.ID, idgen.New(), "b.png")
	if err := c.DeleteProject(bg, f.Owner.ID, f.Project.ID, "VAQ"); err != nil {
		t.Fatal(err)
	}
	var ids []string
	rows, err := d.R.Query(`SELECT id FROM pending_attachments`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if !slices.Equal(ids, []string{kept.ID}) {
		t.Fatalf("left %v", ids)
	}
}

// DeleteStalePending deletes rows older than its cutoff only, and returns
// their blob keys.
func TestDeleteStalePendingCutoff(t *testing.T) {
	c, d, f := newFixture(t)
	old := pending(t, c, f.Owner.ID, f.Project.ID, idgen.New(), "old.png")
	c.Now = func() time.Time { return start.Add(2 * time.Hour) }
	fresh := pending(t, c, f.Owner.ID, f.Project.ID, idgen.New(), "fresh.png")
	keys, err := c.DeleteStalePending(bg, start.Add(time.Hour))
	if err != nil || !slices.Equal(keys, []string{old.BlobKey}) {
		t.Fatalf("%v %v", keys, err)
	}
	if _, err := d.RQ.GetPendingAttachment(bg, fresh.ID); err != nil {
		t.Fatalf("fresh row: %v", err)
	}
}

// A draft's files follow its form to another project (quick create's
// switch): the owner's rows move, another actor's and another draft's stay,
// no event is written, and the create in the new project claims them.
func TestMoveDraft(t *testing.T) {
	c, d, f := newFixture(t)
	agent, err := c.EnsureAgent(bg, f.Owner.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	draft := idgen.New()
	a := pending(t, c, f.Owner.ID, f.Project.ID, draft, "a.png")
	b := pending(t, c, f.Owner.ID, f.Project.ID, draft, "b.png")
	pending(t, c, f.Owner.ID, f.Project.ID, idgen.New(), "other-draft.png")
	pending(t, c, agent.ID, f.Project.ID, draft, "agents.png")
	before, _ := d.RQ.MaxEventSeq(bg)
	if err := c.MoveDraft(bg, f.Owner.ID, draft, f.Other.ID); err != nil {
		t.Fatal(err)
	}
	if after, _ := d.RQ.MaxEventSeq(bg); after != before {
		t.Fatalf("MoveDraft appended %d events", after-before)
	}
	var moved int
	if err := d.R.QueryRow(`SELECT count(*) FROM pending_attachments WHERE project_id = ?`, f.Other.ID).Scan(&moved); err != nil || moved != 2 {
		t.Fatalf("moved %d %v", moved, err)
	}
	if n := pendingCount(t, d); n != 4 {
		t.Fatalf("%d rows", n)
	}
	// Moving again where it already is, or a draft with no rows, is fine.
	if err := c.MoveDraft(bg, f.Owner.ID, draft, f.Other.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.MoveDraft(bg, f.Owner.ID, idgen.New(), f.Other.ID); err != nil {
		t.Fatal(err)
	}
	tk, err := c.CreateTicket(bg, f.Owner.ID, f.Other.ID, core.TicketInput{Title: "There", DraftID: draft})
	if err != nil {
		t.Fatal(err)
	}
	got := ticketAttachments(t, d, tk)
	if _, ok := got[a.ID]; !ok || len(got) != 2 {
		t.Fatalf("claimed %v", got)
	}
	if _, ok := got[b.ID]; !ok {
		t.Fatalf("claimed %v", got)
	}

	// Refusals: a bad draft id, an unknown project, an archived one.
	if err := c.MoveDraft(bg, f.Owner.ID, "junk", f.Project.ID); err == nil {
		t.Error("a bad draft id was taken")
	}
	if err := c.MoveDraft(bg, f.Owner.ID, draft, idgen.New()); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	arc, err := c.CreateProject(bg, f.Owner.ID, core.ProjectInput{Key: "ARX", Name: "Archived"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectArchived(bg, f.Owner.ID, arc.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := c.MoveDraft(bg, f.Owner.ID, draft, arc.ID); err == nil {
		t.Error("an archived project took a draft")
	}
}
