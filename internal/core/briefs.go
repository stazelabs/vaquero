package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// MaxBrief is the most characters a brief may hold (the schema's bound).
const MaxBrief = 200000

// BriefConflict is a brief save refused because the brief changed since the
// caller read it (or, when creating, because one already exists). Current
// is the brief as it is now.
type BriefConflict struct {
	Key     string
	Current gen.Brief
}

func (e *BriefConflict) Error() string {
	return fmt.Sprintf("The brief for %s changed since you read it; it is at revision %d.", e.Key, e.Current.Revision)
}

// SaveBrief writes a project's brief (VAQ-344): what the project is, who it
// is for, its constraints and its first architectural choices, one
// versioned Markdown document per project. It works as SavePlan does:
// baseRevision 0 creates the brief, which must not exist yet; otherwise it
// must be the current revision, else *BriefConflict with the current brief
// and nothing is written. The body is NFC-normalised and trimmed at its
// end. A save that changes nothing writes nothing. Every revision stays in
// brief_revisions. The event (brief.created or brief.revised) is a project
// event carrying only the revision, never the text. An archived project's
// brief can still be written.
func (c *Core) SaveBrief(ctx context.Context, by, projectID, body string, baseRevision int64) (gen.Brief, error) {
	f := fields{}
	body = checked(f, "body", strings.TrimRightFunc(norm.NFC.String(body), isSpace), MaxBrief,
		"Write the brief.", "Keep the brief under 200,000 characters.")
	if baseRevision < 0 {
		f.add("revision", "Send the revision you read, 1 or more, or leave it out to write a new brief.")
	}
	if err := f.err(); err != nil {
		return gen.Brief{}, err
	}
	var b gen.Brief
	err := c.tx(ctx, func(q *gen.Queries) error {
		proj, err := q.GetProject(ctx, projectID)
		if err != nil {
			return notFound(err, "get project")
		}
		now := timefmt.Format(c.Now())
		b, err = q.GetBriefByProject(ctx, proj.ID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if baseRevision != 0 {
				return invalid("revision", proj.Key+" has no brief yet; leave out the revision to write one.")
			}
			b = gen.Brief{ID: idgen.New(), ProjectID: proj.ID, Revision: 1, Body: body, CreatedAt: now, UpdatedAt: now, UpdatedBy: by}
			if err := q.CreateBrief(ctx, gen.CreateBriefParams(b)); err != nil {
				return fmt.Errorf("create brief: %w", err)
			}
			if err := addBriefRevision(ctx, q, b); err != nil {
				return err
			}
			return c.emit(ctx, q, by, EvBriefCreated, proj.ID, "", BriefPayload{Revision: 1})
		case err != nil:
			return fmt.Errorf("get brief: %w", err)
		}
		if baseRevision != b.Revision {
			return &BriefConflict{Key: proj.Key, Current: b}
		}
		if body == b.Body {
			return nil
		}
		b.Revision++
		b.Body, b.UpdatedAt, b.UpdatedBy = body, now, by
		if err := q.UpdateBrief(ctx, gen.UpdateBriefParams{Revision: b.Revision, Body: b.Body, UpdatedAt: now, UpdatedBy: by, ID: b.ID}); err != nil {
			return fmt.Errorf("update brief: %w", err)
		}
		if err := addBriefRevision(ctx, q, b); err != nil {
			return err
		}
		return c.emit(ctx, q, by, EvBriefRevised, proj.ID, "", BriefPayload{Revision: b.Revision})
	})
	if err != nil {
		return gen.Brief{}, err
	}
	return b, nil
}

// addBriefRevision keeps b's current text as its revision.
func addBriefRevision(ctx context.Context, q *gen.Queries, b gen.Brief) error {
	if err := q.AddBriefRevision(ctx, gen.AddBriefRevisionParams{
		BriefID: b.ID, Revision: b.Revision, Body: b.Body, At: b.UpdatedAt, ActorID: b.UpdatedBy,
	}); err != nil {
		return fmt.Errorf("add brief revision: %w", err)
	}
	return nil
}
