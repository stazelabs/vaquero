package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/units"
)

// Audits (VAQ-105, run AC). An audit record says that a kind of audit (qa,
// hygiene, continuity or docs) ran on a project at an instant, by whom, on
// which commit, and which tickets it filed. It gates nothing and carries no
// cadence: the cadence lives in the repo's workflow settings and triage
// decides (AC-R1, AC-R4). Any actor may record, with the workflow on or off.

// AuditKinds are the kinds of audit, in the order they are shown.
var AuditKinds = []string{"qa", "hygiene", "continuity", "docs"}

// MaxAuditTickets is the most tickets one audit lists.
const MaxAuditTickets = 100

// MaxAuditNote is the longest note, in characters.
const MaxAuditNote = 500

const (
	auditKindRule   = "Choose an audit kind: qa, hygiene, continuity or docs."
	auditCommitRule = "A commit is 7 to 64 hexadecimal characters."
	auditTooMany    = "An audit lists at most 100 tickets."
	auditNoteLong   = "Keep the note under 500 characters."
)

var auditCommit = regexp.MustCompile("^[0-9a-f]{7,64}$")

// AuditKindLabel is a kind as shown: "QA", "Hygiene", "Continuity" or
// "Docs"; any other text comes back as it is.
func AuditKindLabel(kind string) string {
	switch kind {
	case "qa":
		return "QA"
	case "hygiene":
		return "Hygiene"
	case "continuity":
		return "Continuity"
	case "docs":
		return "Docs"
	}
	return kind
}

// AuditInput is a record of an audit run: its kind (any case), the commit
// it looked at (optional, 7 to 64 hexadecimal characters, not checked
// against the repo), a note of up to 500 characters and the keys of the
// tickets it filed.
type AuditInput struct {
	Kind, Commit, Note string
	Tickets            []string
}

// RecordAudit records that an audit ran (AC-R3). Refused: a kind that isn't
// one of AuditKinds, a commit that isn't 7 to 64 hexadecimal characters, a
// note over 500 characters or with control characters, more than 100
// tickets, a ticket that doesn't exist or isn't in the project now (old keys
// resolve), and an archived project. Tickets are kept once, in the order
// given. One audit.recorded project event naming the tickets.
func (c *Core) RecordAudit(ctx context.Context, by, projectID string, in AuditInput) (gen.Audit, error) {
	f := fields{}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if !slices.Contains(AuditKinds, kind) {
		f.add("kind", auditKindRule)
	}
	commit := strings.ToLower(strings.TrimSpace(in.Commit))
	if commit != "" && !auditCommit.MatchString(commit) {
		f.add("commit", auditCommitRule)
	}
	note := text(f, "note", norm.NFC.String(in.Note), MaxAuditNote, "", auditNoteLong)
	keys := distinct(in.Tickets)
	if len(keys) > MaxAuditTickets {
		f.add("tickets", auditTooMany)
	}
	if err := f.err(); err != nil {
		return gen.Audit{}, err
	}
	var a gen.Audit
	err := c.tx(ctx, func(q *gen.Queries) error {
		p, err := q.GetProject(ctx, projectID)
		if err != nil {
			return notFound(err, "get project")
		}
		if p.ArchivedAt.Valid {
			return invalid("project", "Restore this project to add tickets.")
		}
		var ids, now []string
		seen := map[string]bool{}
		for _, k := range keys {
			tk, ok := ParseTicketKey(k)
			if !ok {
				return invalid("tickets", "No ticket "+units.Clip(strings.Map(func(r rune) rune {
					if unicode.IsControl(r) {
						return -1
					}
					return r
				}, k), 40)+".")
			}
			t, tp, err := c.ResolveTicket(ctx, q, tk)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					return invalid("tickets", "No ticket "+tk.String()+".")
				}
				return err
			}
			if t.ProjectID != p.ID {
				return invalid("tickets", tk.String()+" isn't in "+p.Key+".")
			}
			if !seen[t.ID] {
				seen[t.ID] = true
				ids = append(ids, t.ID)
				now = append(now, TicketKey{Project: tp.Key, Number: t.Number}.String())
			}
		}
		a, err = q.InsertAudit(ctx, gen.InsertAuditParams{
			ID: idgen.New(), ProjectID: p.ID, Kind: kind, At: timefmt.Format(c.Now()), ActorID: by, CommitSha: commit, Note: note,
		})
		if err != nil {
			return fmt.Errorf("insert audit: %w", err)
		}
		for i, id := range ids {
			if err := q.InsertAuditTicket(ctx, gen.InsertAuditTicketParams{AuditID: a.ID, TicketID: id, Position: int64(i)}); err != nil {
				return fmt.Errorf("insert audit ticket: %w", err)
			}
		}
		return c.emit(ctx, q, by, EvAuditRecorded, p.ID, "", AuditPayload{
			AuditID: a.ID, Kind: kind, Commit: commit, Tickets: nonNil(now), TicketIDs: nonNil(ids),
		})
	})
	return a, err
}
