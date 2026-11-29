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

// AddWorkLog appends an entry to a ticket's work log (VAQ-182, V-R1): what
// was done, apart from the comments, which stay for questions. Entries are
// never edited or deleted, and stay with the ticket through a move to
// another project. One work.logged event on the ticket; the entry's
// session is its event's.
func (c *Core) AddWorkLog(ctx context.Context, by, ticketID, body string) (gen.WorkLog, error) {
	var w gen.WorkLog
	err := c.tx(ctx, func(q *gen.Queries) error {
		t, err := q.GetTicket(ctx, ticketID)
		if err != nil {
			return notFound(err, "get ticket")
		}
		body, err := workLogBody(body)
		if err != nil {
			return err
		}
		w, err = q.InsertWorkLog(ctx, gen.InsertWorkLogParams{ID: idgen.New(), TicketID: t.ID, ActorID: by, Body: body, At: timefmt.Format(c.Now())})
		if err != nil {
			return fmt.Errorf("insert work log: %w", err)
		}
		return c.emit(ctx, q, by, EvWorkLogged, t.ProjectID, t.ID, map[string]string{"entry_id": w.ID})
	})
	return w, err
}
