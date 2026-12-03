// Package web wires the HTTP router. Every route mounts in this file.
//
// NewRouter(handlers.Deps) builds it. In hosted mode LoadAndSave and
// RequireSignIn sit after CrossOrigin and before Faces, skipping /api/v1 and
// /mcp (exactly, or under them); the router decides hosted from Cfg.Mode and
// panics without Deps.SignIn and Deps.Limiter. mountAPI is shared by /api/v1
// and MCP's in-process calls; static.go serves the embedded tree.
// TestEveryWebRouteNeedsSignIn walks the routes in hosted mode,
// TestLocalModeHasNoSignIn holds local mode free of sign-in.
package web

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/stazelabs/vaquero/internal/config"
	"github.com/stazelabs/vaquero/internal/mcpserver"

	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/middleware"
)

// NewRouter builds the full route table. Hosted mode is decided by the
// config, never by what Deps happens to hold: a hosted router without the
// sign-in managers or the limiter panics rather than serve pages open.
func NewRouter(d handlers.Deps) http.Handler {
	hosted := d.Cfg.Mode == config.ModeHosted
	if hosted && (d.SignIn == nil || d.Limiter == nil) {
		panic("web: hosted mode needs Deps.SignIn and Deps.Limiter; refusing to serve pages without sign-in")
	}
	if hosted {
		// A session store error answers the themed 500, logged through
		// d.Logger, never the store's text.
		d.SignIn.SetErrorFunc(handlers.SessionStoreError(d))
	}
	r := chi.NewRouter()
	r.Use(
		middleware.RequestID,
		middleware.Recover(d.Logger),
		middleware.HostCheck(d.Cfg.AllowedHosts(), d.Cfg.PublicHost(), d.Logger),
		middleware.Logger(d.Logger),
		middleware.SecurityHeaders(hsts(d)),
		middleware.CSP,
		middleware.CrossOrigin(d.Logger),
	)
	// Hosted mode only (VAQ-267): the browser's sign-in, then the gate,
	// before the faces and the sidebar, so a refused request reads nothing.
	// The API and MCP take a token, never a cookie: neither is read or set
	// there. The gate stands in front of the 404 and 405 pages too.
	if hosted {
		r.Use(
			notAPI(skipSession(d.SignIn.LoadAndSave)),
			notAPI(skipSession(handlers.SignInState(d))),
			notAPI(middleware.RequireSignIn(handlers.IsSignedIn, middleware.SignInPublic)),
		)
	}
	r.Use(
		// Names and avatars, read on a page's first use (VAQ-149); before
		// BodyLimit, so its themed 413 page shows the owner's face.
		handlers.Faces(d),
		// The sidebar's place, from the path, and its projects, read once
		// on a page's first use (VAQ-171).
		handlers.Nav(d),
		// 1 MiB, except an upload route (middleware.IsUpload): MaxUpload
		// for attachments, MaxIconUpload for project icons.
		middleware.BodyLimit(middleware.MaxBody, handlers.TooLarge(d)),
		// An upload route reads its body under 5 minutes, not the server's
		// 30 s, from the first read of it (VAQ-114): after the sign-in gate
		// and the API token, which answer without reading it.
		middleware.UploadDeadline(middleware.UploadReadTime, middleware.UploadWriteTime),
		// Provenance for every change: the surface and the Vaquero-Client,
		// -Harness, -Model and -Run headers, as reported (core.Origin).
		middleware.Origin,
		// A HEAD for a GET route is served by the GET handler (net/http drops
		// the body), so curl -I and uptime probes see 200, not a redirect.
		chimw.GetHead,
	)
	r.NotFound(handlers.NotFound(d))
	r.MethodNotAllowed(handlers.MethodNotAllowed(d))
	r.Get("/healthz", handlers.Healthz(d))
	if hosted {
		r.Get("/signin", handlers.SignInPage(d))
		r.Post("/signin", handlers.SignInPost(d))
		r.Post("/signout", handlers.SignOutPost(d))
		r.Post("/profile/signout-all", handlers.SignOutAllPost(d))
		// Open on phone (VAQ-300): the page's public address as a code.
		r.Get("/phone", handlers.PhoneCode(d))
		r.Get("/qr.png", handlers.PhoneQR(d))
	}
	r.Handle("/static/*", http.StripPrefix("/static/", staticHandler()))
	// The API: bearer tokens, JSON answers and errors, no cookies. MCP is
	// the same API as tools, behind the same token check, calling apiRoutes
	// in-process as the request's actor.
	auth := middleware.APIToken(middleware.APIAuth{R: d.R, Touch: d.Touch, Now: d.Now, Logger: d.Logger,
		OneUser: true, OwnerID: d.Actor.ID, Agent: d.Core.EnsureAgent})
	apiRoutes := chi.NewRouter()
	apiRoutes.Route("/api/v1", func(r chi.Router) { mountAPI(r, d) })
	// After the token: the request's agent session (Vaquero-Session, or
	// Vaquero-Ancestors), only ever the acting actor's, joins its origin (run
	// Y). Ancestry runs in both modes while there is one user (AE-R6,
	// VAQ-104).
	session := handlers.SessionOrigin(d)
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(middleware.APIHeaders, auth, session)
		mountAPI(r, d)
	})
	r.Route("/mcp", func(r chi.Router) {
		r.Use(middleware.APIHeaders, auth, session)
		// JSON, never the web 404 page: a token opens no page.
		r.NotFound(handlers.APINotFound)
		r.MethodNotAllowed(handlers.APIMethodNotAllowed)
		r.Post("/", mcpserver.Handler(apiRoutes, d.Logger, d.MCPCalls, d.Now, hosted).ServeHTTP)
	})

	r.Get("/events/stream", handlers.Stream(d))
	// Attachment bytes: no project key in the URL, so references survive a
	// key change. The bare id redirects to the canonical name.
	r.Get("/thumbs/{id}", handlers.AttachmentThumb(d))
	r.Get("/attachments/{id}", handlers.AttachmentServe(d))
	r.Get("/attachments/{id}/*", handlers.AttachmentServe(d))
	r.Get("/avatars/{actor}", handlers.AvatarServe(d))
	// Pages: each records the newest event sequence before it reads
	// anything, for its live stream (handlers.PageSeq); so does a form POST
	// whose refusal re-renders its page (fs).
	fs := handlers.FormSeq(d)
	r.Group(func(r chi.Router) {
		r.Use(handlers.PageSeq(d))
		r.Route("/admin", func(r chi.Router) {
			r.Get("/", handlers.AdminHome(d))
			r.Get("/tokens", handlers.AdminTokens(d))
			r.With(fs).Post("/tokens", handlers.AdminTokenCreate(d))
			r.Post("/tokens/{id}/revoke", handlers.AdminTokenRevoke(d))
			r.Get("/mcp", handlers.AdminMCP(d))
			r.Get("/backups", handlers.AdminBackups(d))
			r.Post("/backups/snapshot", handlers.AdminBackupSnapshot(d))
			r.Post("/backups/{name}/delete", handlers.AdminBackupDelete(d))
		})

		r.Get("/", handlers.ProjectList(d))
		r.Get("/profile", handlers.Profile(d))
		r.With(fs).Post("/profile", handlers.ProfileSave(d))
		r.Post("/profile/avatar", handlers.ProfileAvatarSave(d))
		r.Post("/profile/avatar/delete", handlers.ProfileAvatarRemove(d))
		r.Get("/decisions/{id}", handlers.DecisionLink(d))
		r.Get("/inbox", handlers.Inbox(d))
		r.Get("/inbox/count", handlers.InboxCount(d))
		r.Get("/now/fragment", handlers.NowFragment(d))
		r.Get("/suggest/tickets", handlers.SuggestTickets(d))
		r.Post("/inbox/{id}/answer", handlers.InboxAnswer(d))
		r.Post("/inbox/{id}/withdraw", handlers.InboxWithdraw(d))
		r.Post("/inbox/{id}/go", handlers.InboxGo(d))
		r.Post("/tickets/bulk", handlers.TicketsBulk(d))
		r.Post("/tickets/new", handlers.QuickCreate(d))
		r.Get("/my", handlers.MyWork(d))
		r.Get("/list", handlers.AllListView(d))
		r.With(fs).Post("/views", handlers.ViewCreate(d))
		r.Get("/views/{id}", handlers.ViewShow(d))
		r.With(fs).Post("/views/{id}", handlers.ViewUpdate(d))
		r.Post("/views/{id}/delete", handlers.ViewDelete(d))
		r.Get("/live", handlers.Live(d))
		r.Get("/live/fragment", handlers.LiveFragment(d))
		r.Get("/activity", handlers.Activity(d))
		r.Get("/activity/new", handlers.ActivityNew(d))
		r.Get("/search", handlers.Search(d))
		r.Get("/palette", handlers.Palette(d))
		r.Get("/about/licenses", handlers.Licenses(d))
		r.Get("/help", handlers.HelpIndex(d))
		r.Get("/help/{slug}", handlers.HelpArticle(d))
		r.Get("/projects/new", handlers.ProjectNew(d))
		r.With(fs).Post("/projects", handlers.ProjectCreate(d))
		r.Route("/p/{key}", func(r chi.Router) {
			// Focus is the landing page; it takes the board's filters, so an
			// old board address opens it filtered the same way.
			r.Get("/", handlers.ProjectFocus(d))
			r.Get("/focus/fragment", handlers.FocusFragment(d))
			r.Get("/now/{session}/last", handlers.NowLast(d))
			r.Get("/board", handlers.ProjectBoard(d))
			r.Get("/board/fragment", handlers.BoardFragment(d))
			r.Get("/list", handlers.ProjectListView(d))
			r.Get("/brief", handlers.BriefPage(d))
			r.With(fs).Post("/brief", handlers.BriefSave(d))
			r.Get("/trail", handlers.TrailPage(d))
			r.Get("/runs", handlers.RunsList(d))
			// The list's state fragment is off /runs/ so no run name can take it.
			r.Get("/runs-state", handlers.RunsGit(d))
			r.Get("/runs/{name}", handlers.RunPage(d))
			r.Get("/runs/{name}/git", handlers.RunGit(d))
			r.Get("/docs", handlers.Docs(d))
			r.Get("/git-links", handlers.GitLinks(d))
			r.Get("/live", handlers.ProjectLive(d))
			r.Get("/live/fragment", handlers.ProjectLiveFragment(d))
			r.Get("/activity", handlers.ProjectActivity(d))
			r.Get("/activity/new", handlers.ProjectActivityNew(d))
			r.With(fs).Post("/", handlers.ProjectUpdate(d))
			r.Get("/settings", handlers.ProjectSettings(d))
			r.Get("/settings/{section}", handlers.ProjectSettings(d))
			r.Get("/icon", handlers.ProjectIconServe(d))
			r.Post("/icon", handlers.ProjectIconSave(d))
			r.Post("/icon/delete", handlers.ProjectIconRemove(d))
			r.Post("/key", handlers.ProjectKeyChange(d))
			r.With(fs).Post("/workflow", handlers.ProjectWorkflow(d))
			r.With(fs).Post("/repo", handlers.ProjectRepo(d))
			r.Post("/repo/fetch", handlers.ProjectFetch(d))
			r.Post("/triage-statuses", handlers.TriageStatuses(d))
			r.Post("/delete", handlers.ProjectDelete(d))
			r.With(fs).Post("/links", handlers.ProjectLinkCreate(d))
			r.Post("/links/{id}/delete", handlers.ProjectLinkDelete(d))
			r.Post("/archive", handlers.ProjectArchive(d))
			r.Post("/restore", handlers.ProjectRestore(d))
			r.With(fs).Post("/statuses", handlers.StatusCreate(d))
			r.With(fs).Post("/statuses/{id}/rename", handlers.StatusRename(d))
			r.Post("/statuses/{id}/up", handlers.StatusUp(d))
			r.Post("/statuses/{id}/down", handlers.StatusDown(d))
			r.Post("/statuses/{id}/delete", handlers.StatusDelete(d))
			r.With(fs).Post("/milestones", handlers.MilestoneCreate(d))
			r.With(fs).Post("/milestones/{id}", handlers.MilestoneUpdate(d))
			r.With(fs).Post("/tags/{id}/rename", handlers.TagRename(d))
			r.Post("/tags/{id}/delete", handlers.TagDelete(d))
			r.Post("/milestones/{id}/close", handlers.MilestoneClose(d))
			r.Post("/milestones/{id}/reopen", handlers.MilestoneReopen(d))
			r.Get("/files/*", handlers.FileView(d))
			r.Get("/commits/{hash}", handlers.CommitView(d))
			r.Get("/branches/*", handlers.BranchView(d))
			r.Get("/releases/*", handlers.ReleaseView(d))
			r.Get("/file-changes/*", handlers.FileChanges(d))
			r.Get("/new", handlers.TicketNew(d))
			r.Get("/new/fields", handlers.QuickFields(d))
			r.With(fs).Post("/tickets", handlers.TicketCreate(d))
			r.Post("/drafts/{draft}/attachments", handlers.DraftAttachmentUpload(d))
		})
		r.Route("/t/{ticket}", func(r chi.Router) {
			r.Get("/", handlers.TicketShow(d))
			// The edit page is gone (ruling V-R5): fields are edited in place.
			r.Get("/edit", handlers.TicketEditGone(d))
			r.With(fs).Post("/fields", handlers.TicketFields(d))
			r.Get("/tag-targets", handlers.TagTargets(d))
			r.Get("/parent-targets", handlers.ParentTargets(d))
			r.Get("/comments/{id}/edit", handlers.CommentEditForm(d))
			r.Post("/move", handlers.TicketMove(d))
			r.Post("/move-to", handlers.TicketMoveTo(d))
			r.With(fs).Post("/comments", handlers.CommentCreate(d))
			r.Post("/comments/{id}", handlers.CommentUpdate(d))
			r.Post("/comments/{id}/delete", handlers.CommentDelete(d))
			r.With(fs).Post("/links", handlers.LinkCreate(d))
			r.Post("/links/{id}/delete", handlers.LinkDelete(d))
			r.Post("/refs/{id}/delete", handlers.RefDelete(d))
			r.Get("/link-targets", handlers.LinkTargets(d))
			r.Get("/commits", handlers.TicketCommits(d))
			r.Get("/criteria", handlers.TicketCriteria(d))
			r.With(fs).Post("/criteria/{n}", handlers.TicketCriterion(d))
			r.Get("/changes/{seq}", handlers.TicketChanges(d))
			r.Get("/plan", handlers.TicketPlan(d))
			r.With(fs).Post("/plan", handlers.PlanSave(d))
			r.With(fs).Post("/refs", handlers.RefAdd(d))
			r.Post("/approval/ask", handlers.ApprovalAsk(d))
			r.Post("/approval/ask-again", handlers.ApprovalAskAgain(d))
			r.Post("/attachments", handlers.AttachmentUpload(d))
			r.Post("/attachments/{id}/delete", handlers.AttachmentDelete(d))
		})
	})
	return r
}

// hsts is whether a request gets Strict-Transport-Security: in hosted
// mode, one on the public Host when the public URL is https; never in
// local mode.
func hsts(d handlers.Deps) func(*http.Request) bool {
	if d.Cfg.Mode == config.ModeHosted && d.SignIn != nil {
		return d.SignIn.Secure
	}
	return func(*http.Request) bool { return false }
}

// skipSession applies mw to every request but the static files and
// /healthz (VAQ-305): they hold no data, so they never load, write or set a
// session and never read the sign-in. The gate still judges them.
func skipSession(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		wrapped := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p := r.URL.Path; r.URL.RawPath == "" && (p == "/healthz" || strings.HasPrefix(p, "/static/")) {
				next.ServeHTTP(w, r)
				return
			}
			wrapped.ServeHTTP(w, r)
		})
	}
}

// notAPI applies mw to every request but /api/v1's and /mcp's, judged on
// the path chi routes by (the raw path when the request has one).
func notAPI(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		wrapped := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if apiPath(r) {
				next.ServeHTTP(w, r)
				return
			}
			wrapped.ServeHTTP(w, r)
		})
	}
}

// apiPath is whether chi routes r to /api/v1 or /mcp.
func apiPath(r *http.Request) bool {
	p := r.URL.Path
	if r.URL.RawPath != "" {
		p = r.URL.RawPath
	}
	for _, pre := range []string{"/api/v1", "/mcp"} {
		if p == pre || strings.HasPrefix(p, pre+"/") {
			return true
		}
	}
	return false
}

// mountAPI adds the /api/v1 routes to r.
func mountAPI(r chi.Router, d handlers.Deps) {
	r.NotFound(handlers.APINotFound)
	r.MethodNotAllowed(handlers.APIMethodNotAllowed)
	r.Get("/me", handlers.APIMe(d))
	r.Put("/me/password", handlers.APIPasswordSet(d))
	r.Get("/profile", handlers.APIProfile(d))
	r.Patch("/profile", handlers.APIProfileUpdate(d))
	r.Put("/profile/avatar", handlers.APIProfileAvatarUpload(d))
	r.Delete("/profile/avatar", handlers.APIProfileAvatarDelete(d))
	r.Get("/export", handlers.APIExport(d))
	r.Post("/backups/snapshot", handlers.APIBackupSnapshot(d))
	r.Get("/projects", handlers.APIProjects(d))
	r.Get("/projects/{key}", handlers.APIProject(d))
	r.Get("/projects/{key}/statuses", handlers.APIStatuses(d))
	r.Get("/projects/{key}/milestones", handlers.APIMilestones(d))
	r.Get("/projects/{key}/tags", handlers.APITags(d))
	r.Get("/projects/{key}/tickets", handlers.APITickets(d))
	r.Get("/tickets/{ticket}", handlers.APITicket(d))
	r.Get("/projects/{key}/files/*", handlers.APIFile(d))
	r.Get("/projects/{key}/repo/status", handlers.APIRepoStatus(d))
	r.Post("/projects/{key}/repo/fetch", handlers.APIRepoFetch(d))
	r.Get("/tickets/{ticket}/commits", handlers.APITicketCommits(d))
	r.Get("/tickets/{ticket}/criteria", handlers.APICriteria(d))
	r.Get("/search", handlers.APISearch(d))
	r.Get("/events", handlers.APIEvents(d))
	r.Post("/projects", handlers.APIProjectCreate(d))
	r.Patch("/projects/{key}", handlers.APIProjectUpdate(d))
	r.Post("/projects/{key}/key", handlers.APIProjectKey(d))
	r.Post("/projects/{key}/links", handlers.APIProjectLinkCreate(d))
	r.Delete("/projects/{key}/links/{id}", handlers.APIProjectLinkDelete(d))
	r.Put("/projects/{key}/icon", handlers.APIProjectIconUpload(d))
	r.Delete("/projects/{key}/icon", handlers.APIProjectIconDelete(d))
	r.Post("/projects/{key}/statuses", handlers.APIStatusCreate(d))
	r.Patch("/projects/{key}/statuses/{name}", handlers.APIStatusUpdate(d))
	r.Post("/projects/{key}/statuses/{name}/move", handlers.APIStatusMove(d))
	r.Delete("/projects/{key}/statuses/{name}", handlers.APIStatusDelete(d))
	r.Patch("/projects/{key}/tags/{name}", handlers.APITagUpdate(d))
	r.Delete("/projects/{key}/tags/{name}", handlers.APITagDelete(d))
	r.Post("/projects/{key}/milestones", handlers.APIMilestoneCreate(d))
	r.Patch("/projects/{key}/milestones/{name}", handlers.APIMilestoneUpdate(d))
	r.Post("/projects/{key}/milestones/{name}/close", handlers.APIMilestoneClose(d))
	r.Post("/projects/{key}/milestones/{name}/reopen", handlers.APIMilestoneReopen(d))
	r.Get("/projects/{key}/brief", handlers.APIBrief(d))
	r.Put("/projects/{key}/brief", handlers.APIBriefSave(d))
	r.Get("/projects/{key}/trail", handlers.APITrail(d))
	r.Get("/projects/{key}/stopped", handlers.APIStopped(d))
	r.Get("/projects/{key}/runs", handlers.APIRuns(d))
	r.Post("/projects/{key}/runs", handlers.APIRunCreate(d))
	r.Get("/projects/{key}/audits", handlers.APIAudits(d))
	r.Post("/projects/{key}/audits", handlers.APIAuditCreate(d))
	r.Get("/projects/{key}/runs/{name}", handlers.APIRun(d))
	r.Patch("/projects/{key}/runs/{name}", handlers.APIRunUpdate(d))
	r.Delete("/projects/{key}/runs/{name}", handlers.APIRunDelete(d))
	r.Post("/projects/{key}/tickets", handlers.APITicketCreate(d))
	r.Post("/tickets/bulk", handlers.APITicketsBulk(d))
	r.Patch("/tickets/{ticket}", handlers.APITicketPatch(d))
	r.Post("/tickets/{ticket}/move", handlers.APITicketMove(d))
	r.Post("/tickets/{ticket}/move-to", handlers.APITicketMoveTo(d))
	r.Get("/ready", handlers.APIReady(d))
	r.Post("/tickets/{ticket}/claim", handlers.APIClaim(d))
	r.Post("/tickets/{ticket}/heartbeat", handlers.APIHeartbeat(d))
	r.Post("/tickets/{ticket}/unclaim", handlers.APIUnclaim(d))
	r.Post("/tickets/{ticket}/comments", handlers.APICommentCreate(d))
	r.Get("/tickets/{ticket}/work-log", handlers.APIWorkLogList(d))
	r.Post("/tickets/{ticket}/work-log", handlers.APIWorkLogCreate(d))
	r.Patch("/comments/{id}", handlers.APICommentUpdate(d))
	r.Delete("/comments/{id}", handlers.APICommentDelete(d))
	r.Get("/tickets/{ticket}/plan", handlers.APIPlan(d))
	r.Put("/tickets/{ticket}/plan", handlers.APIPlanSave(d))
	r.Get("/tickets/{ticket}/plan/revisions/{n}", handlers.APIPlanRevision(d))
	r.Post("/decisions", handlers.APIDecisionCreate(d))
	r.Get("/decisions", handlers.APIDecisions(d))
	r.Get("/decisions/{id}", handlers.APIDecision(d))
	r.Post("/decisions/{id}/answer", handlers.APIDecisionAnswer(d))
	r.Post("/decisions/{id}/go", handlers.APIDecisionGo(d))
	r.Post("/decisions/{id}/withdraw", handlers.APIDecisionWithdraw(d))
	r.Get("/wait", handlers.APIWait(d))
	r.Get("/tickets/{ticket}/attachments", handlers.APIAttachmentList(d))
	r.Post("/tickets/{ticket}/attachments", handlers.APIAttachmentUpload(d))
	r.Get("/attachments/{id}", handlers.APIAttachmentGet(d))
	r.Delete("/attachments/{id}", handlers.APIAttachmentDelete(d))
	r.Post("/tickets/{ticket}/links", handlers.APILinkCreate(d))
	r.Delete("/links/{id}", handlers.APILinkDelete(d))
	r.Post("/tickets/{ticket}/refs", handlers.APIRefCreate(d))
	r.Delete("/tickets/{ticket}/refs/{id}", handlers.APIRefDelete(d))
	r.Post("/tickets/{ticket}/criteria/{n}", handlers.APICriterionUpdate(d))
	r.Get("/sessions", handlers.APISessions(d))
	r.Post("/sessions", handlers.APISessionStart(d))
	r.Post("/sessions/hook", handlers.APISessionHook(d))
	r.Post("/sessions/{id}/touch", handlers.APISessionTouch(d))
	r.Delete("/sessions/{id}", handlers.APISessionEnd(d))
	r.Get("/tokens", handlers.APITokens(d))
	r.Post("/tokens", handlers.APITokenCreate(d))
	r.Post("/tokens/{prefix}/revoke", handlers.APITokenRevoke(d))
}
