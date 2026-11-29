package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/stazelabs/vaquero/internal/db/gen"
)

// EventFilter is what Activity, the API, the CLI and MCP ask of the events
// (ruling X-R12). A zero field is no condition and adds no SQL.
type EventFilter struct {
	ProjectID      string
	People, Agents bool     // who=owner, who=agents
	ActorID        string   // who=agent:NAME, resolved by the caller
	Kinds          []string // from the groups; empty means every kind but ticket.reordered
	TicketID       string   // the ticket's whole history (ListTicketEvents' three lookups)
	From, To       string   // timefmt instants: at >= From, at < To
	Before, After  int64    // keyset bounds by seq; not both
	Oldest         bool     // the order rows are read in
	Limit          int
}

// EventRow is ListEvents' row plus its actor's kind.
type EventRow struct {
	gen.ListEventsRow
	ActorKind string
}

// activityFilterSQL is the query ListEventsFiltered runs, with its
// arguments. Each condition is added only when its filter is set, so the
// planner sees no "? = ” OR" and can use an index for what is asked.
func activityFilterSQL(f EventFilter) (string, []any, error) {
	if f.Before != 0 && f.After != 0 {
		return "", nil, fmt.Errorf("events: before and after together")
	}
	if f.Limit < 1 {
		return "", nil, fmt.Errorf("events: limit %d", f.Limit)
	}
	var conds []string
	var args []any
	add := func(cond string, a ...any) {
		conds = append(conds, cond)
		args = append(args, a...)
	}
	if f.TicketID != "" {
		add(`e.seq IN (
        SELECT o.seq FROM events o WHERE o.ticket_id = ?
        UNION ALL
        SELECT l.seq FROM events l WHERE l.kind IN ('link.created', 'link.deleted') AND json_extract(l.payload, '$.to_id') = ?
        UNION ALL
        SELECT x.seq FROM event_tickets x WHERE x.ticket_id = ?)`, f.TicketID, f.TicketID, f.TicketID)
	}
	if f.ProjectID != "" {
		add("e.project_id = ?", f.ProjectID)
	}
	switch {
	case f.ActorID != "":
		add("e.actor_id = ?", f.ActorID)
	case f.Agents:
		add("e.actor_id IN (SELECT id FROM actors WHERE kind = 'agent')")
	case f.People:
		add("e.actor_id IN (SELECT id FROM actors WHERE kind = 'human')")
	}
	switch len(f.Kinds) {
	case 0:
		add("e.kind <> 'ticket.reordered'")
	case 1:
		add("e.kind = ?", f.Kinds[0])
	default:
		add("e.kind IN (?"+strings.Repeat(",?", len(f.Kinds)-1)+")", anys(f.Kinds)...)
	}
	if f.From != "" {
		add("e.at >= ?", f.From)
	}
	if f.To != "" {
		add("e.at < ?", f.To)
	}
	// The rows are read in the direction that reaches the page: from the
	// bound outward. before reads down from it, after up from it, and the
	// page is turned to the order asked for afterwards.
	desc := !f.Oldest
	switch {
	case f.Before != 0:
		add("e.seq < ?", f.Before)
		desc = true
	case f.After != 0:
		add("e.seq > ?", f.After)
		desc = false
	}
	order := "ASC"
	if desc {
		order = "DESC"
	}
	q := `SELECT e.seq, e.at, e.actor_id, e.kind, e.project_id, e.ticket_id, e.payload, e.meta,
       coalesce(nullif(a.display_name, ''), a.name), coalesce(p.key, ''),
       coalesce(t.number, 0), coalesce(t.title, ''), coalesce(tp.key, ''), a.kind
FROM events e
JOIN actors a ON a.id = e.actor_id
LEFT JOIN projects p ON p.id = e.project_id
LEFT JOIN tickets t ON t.id = e.ticket_id
LEFT JOIN projects tp ON tp.id = t.project_id
WHERE ` + strings.Join(conds, "\n  AND ") + `
ORDER BY e.seq ` + order + `
LIMIT ?`
	return q, append(args, f.Limit+1), nil
}

func anys(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// ListEventsFiltered reads one page of events by the filter, in the order
// asked for, newest first unless Oldest. It reads Limit+1 rows to say
// whether more match beyond the page in the direction read: older for a
// newest-first first page or a Before page, newer for an After page.
// Run it on the reader.
func ListEventsFiltered(ctx context.Context, db *sql.DB, f EventFilter) (rows []EventRow, more bool, err error) {
	q, args, err := activityFilterSQL(f)
	if err != nil {
		return nil, false, err
	}
	rs, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, fmt.Errorf("list events: %w", err)
	}
	defer rs.Close()
	for rs.Next() {
		var r EventRow
		if err := rs.Scan(&r.Seq, &r.At, &r.ActorID, &r.Kind, &r.ProjectID, &r.TicketID, &r.Payload, &r.Meta,
			&r.ActorName, &r.ProjectKey, &r.TicketNumber, &r.TicketTitle, &r.TicketProjectKey, &r.ActorKind); err != nil {
			return nil, false, fmt.Errorf("list events: %w", err)
		}
		rows = append(rows, r)
	}
	if err := rs.Err(); err != nil {
		return nil, false, fmt.Errorf("list events: %w", err)
	}
	if len(rows) > f.Limit {
		more = true
		rows = rows[:f.Limit]
	}
	// Read ascending (After, or Oldest without Before) but wanted newest
	// first, or the reverse: turn the page.
	readAsc := f.After != 0 || (f.Before == 0 && f.Oldest)
	if readAsc != f.Oldest {
		slices.Reverse(rows)
	}
	return rows, more, nil
}
