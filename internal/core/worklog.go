package core

import (
	"context"
	"fmt"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// MaxWorkLog is the most characters an entry may hold.
const MaxWorkLog = 4000

// workLogBody is an entry's text as stored: in NFC, trimmed and checked.
func workLogBody(body string) (string, error) {
	f := fields{}
	body = checked(f, "body", trimBlock(norm.NFC.String(body)), MaxWorkLog, "Write what was done.", "Keep an entry under 4,000 characters.")
	return body, f.err()
}

// The kinds of work log entry (VAQ-346): an ordinary entry, what was done,
// and a next line, what comes next, which an agent keeps current while it
// works and where it stopped shows. Unlike a session's doing line, a next
// line is durable: it stays after the session ends and is exported.
const (
	WorkLogDone = ""
	WorkLogNext = "next"
)

// AddWorkLog appends an ordinary entry to a ticket's work log: AddWorkLogKind
// with WorkLogDone.
func (c *Core) AddWorkLog(ctx context.Context, by, ticketID, body string) (gen.WorkLog, error) {
	return c.AddWorkLogKind(ctx, by, ticketID, WorkLogDone, body)
}

// AddWorkLogKind appends an entry of kind (WorkLogDone or WorkLogNext) to a
// ticket's work log (VAQ-182, V-R1, VAQ-346): what was done, or what comes
// next, apart from the comments, which stay for questions. Entries are
// never edited or deleted, and stay with the ticket through a move to
// another project; the newest next line is the current one. One
// work.logged event on the ticket, a next line's payload saying so; the
// entry's session is its event's.
func (c *Core) AddWorkLogKind(ctx context.Context, by, ticketID, kind, body string) (gen.WorkLog, error) {
	var w gen.WorkLog
	err := c.tx(ctx, func(q *gen.Queries) error {
		t, err := q.GetTicket(ctx, ticketID)
		if err != nil {
			return notFound(err, "get ticket")
		}
		if kind != WorkLogDone && kind != WorkLogNext {
			return invalid("kind", "An entry is ordinary or next.")
		}
		body, err := workLogBody(body)
		if err != nil {
			return err
		}
		w, err = q.InsertWorkLog(ctx, gen.InsertWorkLogParams{ID: idgen.New(), TicketID: t.ID, ActorID: by, Body: body, At: timefmt.Format(c.Now()), Kind: kind})
		if err != nil {
			return fmt.Errorf("insert work log: %w", err)
		}
		payload := map[string]string{"entry_id": w.ID}
		if kind == WorkLogNext {
			payload["kind"] = kind
		}
		return c.emit(ctx, q, by, EvWorkLogged, t.ProjectID, t.ID, payload)
	})
	return w, err
}
