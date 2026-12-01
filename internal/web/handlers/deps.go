// Package handlers holds the HTTP handlers. Each is func(Deps) http.HandlerFunc.
//
// Handlers read through Deps.R and change the tracker only through
// Deps.Core (TestHandlersNeverWriteDirectly holds it). Deps has two writers
// outside core, Touch (a token's last use) and MCPCalls (the MCP log),
// used only by the token middleware and the MCP server; the same test bans
// handlers from using either. Every answer that names an actor
// (comments, uploads, the API's write answers) names them by
// core.ActorName, the shown name; raw GET /api/v1/events payloads keep the
// identity name. render pops the toast; renderPart draws a fragment into a
// shown page and never pops it.
//
// Web pages, by file: projects.go and project_icon.go (the projects page,
// new project, settings, key change, delete), board.go (Focus, board,
// list, a board drop), tickets.go and fields.go (the ticket page and its
// field saves in place), plan_web.go (the plan editor, references),
// strip.go and commits_cache.go (the lifecycle strip; the commits answer
// cached per repo while main's head and RefStamp hold), files.go and
// filesince.go (the file view, a ticket's commits), docs.go (a project's
// Markdown files), runs.go (the runs list and run page), activity.go and
// activity_filter.go (Activity and its filters, shared with the API),
// live.go (Live and wall mode), inbox.go and approvals.go (the inbox and
// the ticket page's decision cards), mywork.go, workthis.go (Work this's
// line), nav.go and faces.go (the sidebar's place and lazy reads; the
// request's faces), stream.go (the server-sent events stream), search.go,
// help.go, profile.go, attachments.go (uploads, downloads, previews),
// admin.go, admin_backups.go and admin_mcp.go (the /admin pages),
// about.go, signin.go (hosted mode's sign-in, sign-out and the gate's
// state), linktargets.go, misc.go, linker.go (the Markdown linker's resolved names),
// gitlinks.go (the git-name lookup), gitviews.go (the branch, release and
// commit views), tiermap.go (the tier map form).
//
// The REST API is api_*.go: api.go and api_read.go (projects, tickets,
// events), api_write.go (ticket writes and the per-project name lookups),
// api_view.go (?view=summary and the claim warning), api_bulk.go,
// api_claims.go (ready, claim, heartbeat, unclaim, the plan queue),
// api_decisions.go, api_plans.go, api_worklog.go, api_runs.go,
// api_refs.go, api_git.go (files, repo status, commits, fetch),
// api_sessions.go (sessions, the session origin, the hook route),
// api_wait.go, api_events.go, api_export.go, api_tags.go,
// api_statuses.go, api_milestones.go, api_attachments.go,
// api_projectlinks.go, api_profile.go and api_tokens.go. MCP reaches the
// same routes in-process (web.mountAPI).
package handlers

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/stazelabs/vaquero/internal/blobs"
	"github.com/stazelabs/vaquero/internal/config"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/runs"
	"github.com/stazelabs/vaquero/internal/signin"
	"github.com/stazelabs/vaquero/internal/web/middleware"
)

// Deps is everything a handler may use.
type Deps struct {
	Cfg    config.Config
	DB     *sql.DB      // writer pool; only /healthz pings it
	R      *gen.Queries // reader: every read on a request path
	RDB    *sql.DB      // the reader pool itself, for the hand-written search query
	Core   *core.Core   // every change
	Actor  gen.Actor    // who changes things: the local owner in local mode
	Logger *slog.Logger
	// Touch records an API token's last use: the API middleware's one write.
	Touch middleware.Toucher
	// MCPCalls keeps the MCP activity log (mcp_calls, not a tracker table).
	MCPCalls MCPCallLog
	// RenewLocalToken (nil in tests) makes sure the local token file holds a
	// live token; called after a revoke, in case it was the local one.
	RenewLocalToken func(context.Context) error
	// BackupDir is where snapshots are kept: one is saved before a project
	// is deleted, and the admin backups page lists, takes and deletes them.
	BackupDir string
	Now       func() time.Time
	// Started is when the server started, for the admin page's uptime.
	Started time.Time
	// BrewService (nil in tests: no) reports whether brew services runs this
	// server; serve asks the service manager once, on first use.
	BrewService func() bool
	// Blobs holds attachment bytes, written only through it; Instance is
	// this database's instance id, which names the blob keys.
	Blobs    blobs.Store
	Instance string
	// Git reads projects' repos; the same value as Core.Git.
	Git *gitread.Repos
	// Files compares approvals' pinned files with main for readiness
	// (readiness.NewFiles over Git, kept for its cache); nil makes one
	// over Git each time it is asked for.
	Files readiness.Files
	// Commits keeps the ticket page's commits answers while main stays
	// put (NewCommitsCache, ruling V-R38); nil keeps none.
	Commits *CommitsCache
	// GitLinks keeps the git-links route's answers while main stays put
	// (NewGitLinksCache, VAQ-226); nil keeps none.
	GitLinks *GitLinksCache
	// GitGate bounds the git work of the git-links and commits routes
	// across tabs (NewGitGate(MaxGitBatches), VAQ-276); nil bounds none.
	GitGate *GitGate
	// RunGit reads runs' state over Git, keeping its ancestry answers; the
	// same value as Core.RunGit. Nil makes one over Git each time.
	RunGit *runs.Git

	// SignIn and Limiter are hosted mode's browser sign-in and its limit
	// on password tries (VAQ-267); both nil in local mode, where no page
	// asks anyone to sign in.
	SignIn  *signin.Manager
	Limiter *signin.Limiter

	// Shutdown closes when the server starts shutting down, ending open
	// live-update streams. StreamPoll is how often a stream checks for
	// changes (one second when zero).
	Shutdown   <-chan struct{}
	StreamPoll time.Duration
}

// MCPCallLog records an MCP tool call (mcpserver.CallLog).
type MCPCallLog interface {
	RecordMCPCall(ctx context.Context, arg gen.RecordMCPCallParams) error
}

// runGit is the runs reader.
func (d Deps) runGit() *runs.Git {
	if d.RunGit != nil {
		return d.RunGit
	}
	return runs.NewGit(d.Git)
}

// files is the readiness file checker: none without git (pins are then
// unchecked, never passed).
func (d Deps) files() readiness.Files {
	if d.Git == nil {
		return nil
	}
	if d.Files != nil {
		return d.Files
	}
	return readiness.NewFiles(d.Git)
}
