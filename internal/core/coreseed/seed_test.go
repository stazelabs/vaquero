package coreseed_test

import (
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/blobs"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/core/coreseed"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
)

// The seed carries every event payload shape this release writes, so the
// upgrade fixture made from it does too: a description edit with its
// before and after text, a tag rename naming its tickets, a reorder, and
// the owner's profile (a display name and an avatar, VAQ-149), and a
// ticket created with a draft's file (VAQ-6).
func TestSeedCarriesThisReleasesPayloads(t *testing.T) {
	d := dbtest.New(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	c := core.New(d.W, func() time.Time { return now })
	c.BlobStore = "sqlite"
	if err := coreseed.Seed(t.Context(), c, d.Q, blobs.NewSQLite(d.W, d.R, func() time.Time { return now }), "01jx00000000000000000seed00", now); err != nil {
		t.Fatal(err)
	}
	for what, query := range map[string]string{
		"a description edit": `SELECT count(*) FROM events WHERE kind = 'ticket.updated'
			AND json_extract(payload, '$.body_before') IS NOT NULL AND json_extract(payload, '$.body_after') IS NOT NULL`,
		"a tag rename naming its tickets": `SELECT count(*) FROM events WHERE kind = 'tag.renamed'
			AND json_array_length(json_extract(payload, '$.ticket_ids')) = 1`,
		"a reorder": `SELECT count(*) FROM events WHERE kind = 'ticket.reordered'`,
		"a display name": `SELECT count(*) FROM events WHERE kind = 'actor.updated'
			AND json_extract(payload, '$.changes.display_name') IS NOT NULL`,
		"an avatar": `SELECT count(*) FROM events WHERE kind = 'actor.updated'
			AND json_extract(payload, '$.changes.avatar') IS NOT NULL`,
		"a held question": `SELECT count(*) FROM decisions WHERE kind = 'question' AND state = 'answered' AND held = 1`,
		"a held approval": `SELECT count(*) FROM decisions WHERE kind = 'approval' AND state = 'answered' AND held = 1`,
		"a session's id in meta": `SELECT count(*) FROM events WHERE json_extract(meta, '$.session_id') IS NOT NULL
			AND json_extract(meta, '$.session') IS NOT NULL AND kind <> 'work.logged'`,
		"a work log entry in a session": `SELECT count(*) FROM events WHERE kind = 'work.logged'
			AND json_extract(meta, '$.session_id') IS NOT NULL`,
		"a work log entry": `SELECT count(*) FROM work_log WHERE actor_id NOT IN (SELECT actor_id FROM sessions)`,
		"a next line":      `SELECT count(*) FROM work_log WHERE kind = 'next'`,
		"a run with its tickets": `SELECT count(*) FROM runs r WHERE r.name = 'run-1'
			AND (SELECT count(*) FROM run_tickets rt WHERE rt.run_id = r.id) = 2`,
		"a run made with its tickets": `SELECT count(*) FROM events WHERE kind = 'run.created'
			AND json_extract(payload, '$.name') = 'run-1' AND json_array_length(json_extract(payload, '$.ticket_ids')) = 2`,
		"a run changed, adding, removing and moving": `SELECT count(*) FROM events WHERE kind = 'run.updated'
			AND json_array_length(json_extract(payload, '$.added')) = 1 AND json_array_length(json_extract(payload, '$.removed')) = 1
			AND json_array_length(json_extract(payload, '$.moved')) = 1`,
		"a removed run": `SELECT count(*) FROM events WHERE kind = 'run.removed'
			AND json_extract(payload, '$.name') NOT IN (SELECT name FROM runs)`,
		"an audit record": `SELECT count(*) FROM audits a WHERE a.kind = 'hygiene' AND a.commit_sha <> '' AND a.note <> ''
			AND (SELECT count(*) FROM audit_tickets t WHERE t.audit_id = a.id) = 1`,
		"an audit.recorded event": `SELECT count(*) FROM events WHERE kind = 'audit.recorded'
			AND json_array_length(json_extract(payload, '$.ticket_ids')) = 1`,
		"a saved view": `SELECT count(*) FROM events WHERE kind = 'view.created'
			AND json_extract(payload, '$.view_id') IN (SELECT id FROM views)`,
		"a view renamed": `SELECT count(*) FROM events WHERE kind = 'view.updated'
			AND json_array_length(json_extract(payload, '$.changes.name')) = 2`,
		"a view deleted": `SELECT count(*) FROM events WHERE kind = 'view.deleted'
			AND json_extract(payload, '$.view_id') NOT IN (SELECT id FROM views)`,
		"a ticket created with its draft's file": `SELECT count(*) FROM events WHERE kind = 'ticket.created'
			AND json_array_length(json_extract(payload, '$.attachments')) = 1
			AND json_extract(payload, '$.attachments[0].id') IN (SELECT id FROM attachments WHERE name = 'pasted.png')`,
		"a ticket with a plain and a Given/When/Then criterion": `SELECT count(*) FROM tickets t WHERE t.next_ac = 3
			AND (SELECT count(*) FROM criteria c WHERE c.ticket_id = t.id AND c.form = 'line' AND c.state = 'met') = 1
			AND (SELECT count(*) FROM criteria c WHERE c.ticket_id = t.id AND c.form = 'gwt' AND c.state = 'open') = 1`,
		"a criterion met with a test": `SELECT count(*) FROM events WHERE kind = 'criterion.updated'
			AND json_extract(payload, '$.state') = 'met' AND json_extract(payload, '$.evidence[0].kind') = 'test'
			AND (SELECT count(*) FROM criterion_evidence WHERE kind = 'test') = 1`,
		"a brief with two revisions": `SELECT count(*) FROM briefs b WHERE b.revision = 2
			AND (SELECT count(*) FROM brief_revisions r WHERE r.brief_id = b.id) = 2`,
		"a brief revised": `SELECT count(*) FROM events WHERE kind = 'brief.revised'
			AND json_extract(payload, '$.revision') = 2 AND ticket_id IS NULL`,
		"an assumption confirmed": `SELECT count(*) FROM decisions WHERE basis = 'assumed' AND state = 'answered' AND source <> ''`,
		"an assumption open":      `SELECT count(*) FROM decisions WHERE basis = 'assumed' AND state = 'open'`,
		"a found ruling":          `SELECT count(*) FROM events WHERE kind = 'decision.ruled' AND json_extract(payload, '$.basis') = 'found'`,
		"a held answer's event": `SELECT count(*) FROM events WHERE kind = 'decision.answered'
			AND json_extract(payload, '$.held') = 1 AND json_extract(payload, '$.kind') = 'question'`,
	} {
		var n int
		if err := d.R.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if n != 1 {
			t.Errorf("%s: %d events, want 1", what, n)
		}
	}
}
