package core

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// Pending attachments (VAQ-6, ruling AD-R12) are files pasted into the
// new-ticket form before its ticket exists. The form carries a draft id;
// each upload stores its bytes under the usual attachments/{instance}/{id}
// key and then a pending_attachments row under that draft. CreateTicket
// with the draft's id (TicketInput.DraftID) moves the draft's rows, the
// same actor's in the same project, into attachments inside its one
// transaction, keeping each id, blob key and upload time, so no bytes
// move; its one ticket.created event lists them. A draft never claimed
// is deleted after PendingKeep by the sweep (DeleteStalePending), which
// then deletes the bytes.
//
// The pending rows' writes are the event-free exceptions beside
// Heartbeat, TouchSession and PruneSessions (the owner, 2026-11-26): a
// draft is not a change to the tracker until its ticket is created, and
// that creation is the event.

// PendingKeep is how long a draft's files wait for their ticket.
const PendingKeep = 24 * time.Hour

// AddPendingAttachment records a file under draftID in projectID, by by.
// The caller has already stored the bytes under in.BlobKey (in.TicketID is
// ignored). It checks the file as AddAttachment does, needs a draft id
// that is a ULID and a project that isn't archived, and records the blob
// store with the first file, as AddAttachment does. It writes no event.
func (c *Core) AddPendingAttachment(ctx context.Context, by, projectID, draftID string, in AttachmentInput) (gen.PendingAttachment, error) {
	var a gen.PendingAttachment
	err := c.tx(ctx, func(q *gen.Queries) error {
		p, err := q.GetProject(ctx, projectID)
		if err != nil {
			return notFound(err, "get project")
		}
		if p.ArchivedAt.Valid {
			return invalid("project", "Restore this project to add tickets.")
		}
		if !idgen.Valid(draftID) {
			return invalid("draft", "Reload the form and add the file again.")
		}
		name, ctype, err := checkFile(in)
		if err != nil {
			return err
		}
		now := timefmt.Format(c.Now())
		id := in.ID
		if id == "" {
			id = idgen.New()
		}
		a, err = q.CreatePendingAttachment(ctx, gen.CreatePendingAttachmentParams{
			ID: id, DraftID: draftID, ProjectID: p.ID, UploadedBy: by, Name: name,
			ContentType: ctype, Size: in.Size, BlobKey: in.BlobKey, CreatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("create pending attachment: %w", err)
		}
		return c.recordBlobStore(ctx, q, now)
	})
	return a, err
}

// claimDraft moves draftID's pending rows, by's in project, onto ticket
// inside the caller's transaction and returns them for the event, in
// upload order. A draft with no such rows gives none.
func claimDraft(ctx context.Context, q *gen.Queries, by, projectID, ticketID, draftID string) ([]AttachmentRef, error) {
	if draftID == "" {
		return nil, nil
	}
	rows, err := q.ClaimPendingAttachments(ctx, gen.ClaimPendingAttachmentsParams{
		TicketID: ticketID, DraftID: draftID, UploadedBy: by, ProjectID: projectID,
	})
	if err != nil {
		return nil, fmt.Errorf("claim pending attachments: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if err := q.DeleteDraftPending(ctx, gen.DeleteDraftPendingParams{DraftID: draftID, UploadedBy: by, ProjectID: projectID}); err != nil {
		return nil, fmt.Errorf("delete pending attachments: %w", err)
	}
	slices.SortFunc(rows, func(a, b gen.Attachment) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	refs := make([]AttachmentRef, len(rows))
	for i, r := range rows {
		refs[i] = AttachmentRef{ID: r.ID, Name: r.Name}
	}
	return refs, nil
}

// DeleteStalePending deletes the pending rows uploaded before before (the
// sweep passes now less PendingKeep) and returns their blob keys, so the
// caller can delete the bytes and previews. It writes no event.
func (c *Core) DeleteStalePending(ctx context.Context, before time.Time) ([]string, error) {
	var keys []string
	err := c.tx(ctx, func(q *gen.Queries) error {
		var err error
		keys, err = q.DeleteStalePending(ctx, timefmt.Format(before))
		if err != nil {
			return fmt.Errorf("delete stale pending attachments: %w", err)
		}
		return nil
	})
	slices.Sort(keys)
	return keys, err
}

// MoveDraft moves draftID's pending rows, by's own, into projectID, for a
// create form whose project changed after files were pasted (quick create's
// project switch, VAQ-6): the body keeps its /attachments/ links and the
// create in the new project claims the files. Rows of another actor or
// draft are untouched, a draft with no rows is no error, and nothing is
// written as an event. The project must exist and not be archived.
func (c *Core) MoveDraft(ctx context.Context, by, draftID, projectID string) error {
	return c.tx(ctx, func(q *gen.Queries) error {
		p, err := q.GetProject(ctx, projectID)
		if err != nil {
			return notFound(err, "get project")
		}
		if p.ArchivedAt.Valid {
			return invalid("project", "Restore this project to add tickets.")
		}
		if !idgen.Valid(draftID) {
			return invalid("draft", "Reload the form and add the file again.")
		}
		if err := q.MovePendingDraft(ctx, gen.MovePendingDraftParams{ProjectID: p.ID, DraftID: draftID, UploadedBy: by}); err != nil {
			return fmt.Errorf("move pending attachments: %w", err)
		}
		return nil
	})
}
