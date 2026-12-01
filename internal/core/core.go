// Package core is the only code that changes the tracker.
//
// Every operation runs in one writer transaction: it validates its input,
// makes its change, appends exactly one row to events, and commits. A
// refused operation writes nothing, and so does an update that changes
// nothing. The web UI, the REST API and MCP all call these functions, so
// they cannot disagree about what an operation does. Three operations are
// signs of life or housekeeping and append no event: a claim's Heartbeat,
// an agent session's TouchSession, and PruneSessions (sessions.go, run Y).
// Sessions are presence, written only here but never exported.
// TestEveryOperationEmitsOneEventOrNothing covers every operation.
//
// emit (events.go) writes the event. With it, in the same transaction, it
// writes the event's event_tickets rows (every id in payload.ticket_ids
// but its own ticket_id: derived data, not a second event), stores the
// context's Origin (origin.go: WithOrigin, OriginFrom; as reported, never
// identity) as the event's meta, and marks the acting actor's own live
// session active when the origin names it (MarkSessionActive).
//
// Errors: *Invalid{Fields} maps a form field to a sentence-case message;
// ErrNotFound; *Conflict carries the current ticket when a save's version
// is stale; *PlanConflict the current plan; *MergeRefused a tag rename onto
// a name the project already has, without merge. api.FromCore maps
// Invalid, ErrNotFound, Conflict and PlanConflict to HTTP.
//
// Where each area lives: projects.go (create, update, archive, key change,
// delete), statuses.go, milestones.go, tickets.go and patch.go (create,
// import, patch, ResolveTicket; text stored in NFC, text.go), move.go
// (a board drop), moveproject.go (a move to another project, keeping old
// keys), keys.go (ParseTicketKey), tags.go, links.go (ticket links and
// blocking loops), projectlinks.go, comments.go, worklog.go,
// attachments.go, icons.go, profile.go and actors.go (the owner's profile,
// agents by name), tokens.go, claims.go, sessions.go, plans.go,
// decisions.go and steps.go (asking, answering, holding and Go),
// filepins.go and refs.go (repo references and the files an approval
// pins), runs.go, runapprovals.go and followruns.go (runs and their merge
// and release approvals), tiers.go (tiers and the tier map), events.go and
// kindgroups.go (event kinds, payloads and Activity's kind groups,
// TestEveryKindInAGroup).
//
// Reads that only display data do not go through core; callers use the
// reader queries directly.
//
// The struct is Core{DB, Now, Git, RunGit, Logger}. More areas: pending.go
// (AddPendingAttachment, MoveDraft, DeleteStalePending: a new ticket's draft
// files, no event; CreateTicket claims the draft's rows in its own
// transaction and event), audits.go (RecordAudit, one audit.recorded),
// views.go (CreateView, UpdateView, DeleteView; view.* events in the Access
// group), password.go (SetPassword: the owner acting directly only,
// argon2id, 12 to 1024 characters, one owner.password_set in the Access
// group, and it ends every sign-in; EndSignIns, no event; CheckPassword and
// PasswordSet are reads, constant time against a dummy hash when none is
// set).
package core

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/runs"
)

// Core makes changes to the tracker.
type Core struct {
	DB  *sql.DB          // the writer pool
	Now func() time.Time // injected so tests control time

	// BlobStore names the attachment backend ("sqlite", "dir" or "s3"). The
	// first attachment records it in settings when nothing has yet.
	BlobStore string
	// BlobLocation is where that backend keeps the bytes (blobs.Location),
	// recorded with BlobStore as blob_location.
	BlobLocation string
	// Git reads a project's repo; a repo path is checked through it. Nil
	// refuses a repo path ("Git isn't installed, so repository features are
	// off.").
	Git *gitread.Repos
	// RunGit reads runs' state over Git, keeping its ancestry answers
	// (runs.Git); serve shares one with the handlers. Nil reads through a
	// new one each call.
	RunGit *runs.Git
	// Logger takes the warnings of background work (FollowRuns); nil logs
	// nothing.
	Logger *slog.Logger
}

// runGit is the runs reader over c.Git.
func (c *Core) runGit() *runs.Git {
	if c.RunGit != nil {
		return c.RunGit
	}
	return runs.NewGit(c.Git)
}

// New returns a Core writing through db.
func New(db *sql.DB, now func() time.Time) *Core { return &Core{DB: db, Now: now} }

// tx runs fn in one writer transaction, committing when it returns nil.
func (c *Core) tx(ctx context.Context, fn func(q *gen.Queries) error) error {
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// Rollback after a commit is a no-op; after an error or a panic it
	// frees the writer's only connection.
	defer func() { _ = tx.Rollback() }()
	if err := fn(gen.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// nullString is s as a nullable column: NULL when empty.
func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
