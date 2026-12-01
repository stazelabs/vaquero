package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/signin"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// Agent sessions (run Y, VAQ-234). A session is the vaquero mcp process a
// harness runs (ruling Y-R1): the bridge registers it, touches it and ends
// it. Other processes in the session (a hook, a vaquero command in its
// shell) find it by their ancestors (ruling Y-R2).

// Session headers: the bridge sends the session's id on every /mcp post;
// the CLI and hooks send their ancestors' process ids, nearest first.
const (
	SessionHeader   = "Vaquero-Session"
	AncestorsHeader = "Vaquero-Ancestors"
)

// maxAncestors is the most pids Vaquero-Ancestors may hold; a longer list
// is ignored whole, as is any malformed one.
const maxAncestors = 64

// errNoSession answers a call for the request's own session made outside
// one.
var errNoSession = api.Fail(http.StatusUnprocessableEntity, "no_session", "This call isn't in a session; run it through vaquero mcp.")

// sessionRef is a session a request resolved to, with its harness pid
// (0 when unknown).
type sessionRef struct {
	ID, Name, ActorID string
	PID               int64
	// Depth is the ancestor position the session matched at, 0 nearest;
	// 0 too for one found by the Vaquero-Session header.
	Depth int
}

// SessionOrigin resolves the request's session into its core.Origin
// (Session, SessionID), after APIToken so it knows the acting actor. A
// Vaquero-Session naming a live session of the acting actor's attaches it;
// else Vaquero-Ancestors attaches the acting actor's live session whose
// harness pid is the nearest in the list (in both modes while there is one
// user: AE-R6, VAQ-104). Anything else (an
// unknown, ended or lapsed session, another actor's, a malformed header)
// is ignored silently: no session, no error. mcpserver's in-process calls
// carry the /mcp request's origin, so a bridge's session reaches its tools.
func SessionOrigin(d Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor := apiActor(r)
			if s, ok := resolveSession(r, d, func(id string) bool { return id == actor.ID }); ok {
				ctx := r.Context()
				o := core.OriginFrom(ctx)
				o.Session, o.SessionID = s.Name, s.ID
				r = r.WithContext(core.WithOrigin(ctx, o))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sessionLiveAfter is the seen_at a live session is newer than.
func sessionLiveAfter(d Deps) string { return timefmt.Format(d.Now().Add(-core.SessionLapse)) }

// resolveSession finds the request's session among the live sessions of
// the actors accepts takes: Vaquero-Session first, then Vaquero-Ancestors,
// in both modes. A read that fails resolves nothing.
func resolveSession(r *http.Request, d Deps, accepts func(actorID string) bool) (sessionRef, bool) {
	ctx := r.Context()
	if id := strings.TrimSpace(r.Header.Get(SessionHeader)); id != "" && len(id) <= 64 {
		s, err := d.R.GetSession(ctx, id)
		if err == nil && accepts(s.ActorID) && !s.EndedAt.Valid && s.SeenAt > sessionLiveAfter(d) {
			return sessionRef{ID: s.ID, Name: s.Name, ActorID: s.ActorID, PID: s.HarnessPid}, true
		}
	}
	// Ancestry runs in both modes (AE-R6): hosted mode has one user, so a
	// process on this machine is as much the owner's as in local mode.
	// VAQ-104 (more users) revisits it.
	pids, ok := requestAncestors(r, d)
	if !ok {
		return sessionRef{}, false
	}
	return sessionByAncestors(r, d, pids, accepts)
}

// sessionByAncestors is the accepted actors' live session whose harness pid
// comes earliest in pids (the nearest ancestor); when two share that pid
// (a reused pid, a harness that restarted its server), the newest started.
func sessionByAncestors(r *http.Request, d Deps, pids []int64, accepts func(actorID string) bool) (sessionRef, bool) {
	rows, err := d.R.ListSessionsByPIDs(r.Context(), gen.ListSessionsByPIDsParams{LiveAfter: sessionLiveAfter(d), Pids: pids})
	if err != nil {
		return sessionRef{}, false
	}
	for depth, pid := range pids {
		// Rows are newest first, so the first match is the newest.
		for _, s := range rows {
			if s.HarnessPid == pid && accepts(s.ActorID) {
				return sessionRef{ID: s.ID, Name: s.Name, ActorID: s.ActorID, PID: s.HarnessPid, Depth: depth}, true
			}
		}
	}
	return sessionRef{}, false
}

// requestAncestors is the process ids a request's Vaquero-Ancestors names,
// read only from this machine (VAQ-308): a remote vaquero mcp sends the pids
// of another machine, which can match an unrelated harness here. The peer
// must be a loopback address and the Host not the public one (a tunnel's
// agent connects from loopback with the public Host).
func requestAncestors(r *http.Request, d Deps) ([]int64, bool) {
	h := r.Header.Get(AncestorsHeader)
	if h == "" || !loopbackPeer(r) || !signin.Loopback(r, d.Cfg) {
		return nil, false
	}
	return parseAncestors(h)
}

// loopbackPeer is whether the connection comes from a loopback address.
func loopbackPeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(strings.TrimSpace(host))
	return err == nil && a.Unmap().IsLoopback()
}

// parseAncestors reads "pid,pid,…": 1 to maxAncestors positive numbers.
func parseAncestors(h string) ([]int64, bool) {
	h = strings.TrimSpace(h)
	if h == "" {
		return nil, false
	}
	parts := strings.Split(h, ",")
	if len(parts) > maxAncestors {
		return nil, false
	}
	pids := make([]int64, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.ParseInt(strings.TrimSpace(p), 10, 32)
		if err != nil || n <= 0 {
			return nil, false
		}
		pids = append(pids, n)
	}
	return pids, true
}

// ownSession is the session a call for "its own session" means: the one
// SessionOrigin attached; else, for the owner (whose hooks and shell
// commands run without an agent name in an agent's session), any actor's
// live session that the headers resolve to. Core lets the owner touch and
// end any session.
func ownSession(r *http.Request, d Deps) (sessionRef, bool) {
	actor := apiActor(r)
	if o := core.OriginFrom(r.Context()); o.SessionID != "" {
		ref := sessionRef{ID: o.SessionID, Name: o.Session, ActorID: actor.ID}
		if s, err := d.R.GetSession(r.Context(), o.SessionID); err == nil {
			ref.PID = s.HarnessPid
		}
		return ref, true
	}
	if actor.ID != d.Actor.ID {
		return sessionRef{}, false
	}
	return resolveSession(r, d, func(string) bool { return true })
}

// sessionRequest is POST /api/v1/sessions' body.
type sessionRequest struct {
	Harness    string `json:"harness"`
	Model      string `json:"model"`
	HarnessPID int    `json:"harness_pid"`
	Worktree   string `json:"worktree"`
	RepoRoot   string `json:"repo_root"`
	Branch     string `json:"branch"`
}

// APISessionStart is POST /api/v1/sessions: registers a session acting as
// the caller (vaquero mcp does, at its start). Answers 201 with the session
// and the other live sessions sharing its worktree or branch.
func APISessionStart(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in sessionRequest
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		started, err := d.Core.StartSession(r.Context(), apiActor(r).ID, core.SessionInput{
			Harness: in.Harness, Model: in.Model, HarnessPID: in.HarnessPID,
			Worktree: in.Worktree, RepoRoot: in.RepoRoot, Branch: in.Branch,
		})
		if err != nil {
			apiFail(w, r, d, api.FromCore(err, nil), err)
			return
		}
		s, err := sessionDTO(r, d, started.Session.ID)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		out := api.SessionStarted{Session: s, Shared: []api.SharedSession{}}
		ids := make([]string, len(started.Shared))
		for i, o := range started.Shared {
			ids[i] = o.ID
		}
		holds := sessionHolds(r.Context(), d, sessionRows(r.Context(), d, ids))
		for _, o := range started.Shared {
			out.Shared = append(out.Shared, api.SharedSession{Session: o.Name, Branch: o.Branch, Worktree: o.Worktree, Holds: holds[o.ID]})
		}
		api.WriteJSON(w, http.StatusCreated, out)
	}
}

// touchRequest is POST /api/v1/sessions/{id}/touch's body: a field left
// out stays as it is. Branch is the branch the session is on now; Active
// says it just did something (the bridge sends it after a tool call, never
// on its timed touch; ruling Z-R8).
type touchRequest struct {
	Waiting   *string   `json:"waiting"`
	WaitingOn *[]string `json:"waiting_on"`
	Doing     *string   `json:"doing"`
	Branch    *string   `json:"branch"`
	Active    bool      `json:"active"`
}

// APISessionTouch is POST /api/v1/sessions/{id}/touch: a sign of life,
// with what the session waits on and does. It writes no event. The id
// "current" is the request's own session (Vaquero-Session, or its
// ancestors), so set_doing and vaquero session doing needn't know it; none
// is a 422.
func APISessionTouch(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in touchRequest
		if r.ContentLength != 0 {
			if f := api.Decode(r, &in); f != nil {
				api.WriteFailure(w, f)
				return
			}
		}
		id := chi.URLParam(r, "id")
		if id == "current" {
			s, ok := ownSession(r, d)
			if !ok {
				api.WriteFailure(w, errNoSession)
				return
			}
			id = s.ID
		}
		s, err := d.Core.TouchSession(r.Context(), apiActor(r).ID, id, core.SessionState{
			Waiting: in.Waiting, WaitingOn: in.WaitingOn, Doing: in.Doing, Branch: in.Branch, Active: in.Active,
		})
		if errors.Is(err, core.ErrNotFound) {
			api.WriteFailure(w, api.NotFound("No live session "+clipID(id)+"."))
			return
		}
		if err != nil {
			apiFail(w, r, d, api.FromCore(err, nil), err)
			return
		}
		dto, err := sessionDTO(r, d, s.ID)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, dto)
	}
}

// clipID is an id from a URL fit to quote in a message.
func clipID(id string) string {
	if len(id) > 26 {
		id = id[:26]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, id)
}

// APISessionEnd is DELETE /api/v1/sessions/{id}: ends a session (the
// bridge's input closed). Ending one already ended is no error. 204.
func APISessionEnd(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := d.Core.EndSession(r.Context(), apiActor(r).ID, id); err != nil {
			if errors.Is(err, core.ErrNotFound) {
				api.WriteFailure(w, api.NotFound("No session "+clipID(id)+"."))
				return
			}
			apiFail(w, r, d, api.FromCore(err, nil), err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// sessionsKeepEnded is how far back GET /api/v1/sessions?all=1 reaches for
// ended sessions.
const sessionsKeepEnded = 24 * time.Hour

// APISessions is GET /api/v1/sessions: the live sessions, oldest start
// first; ?all=1 adds those ended in the last day. The caller's own session
// (ownSession) is marked current.
func APISessions(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		all := r.URL.Query().Get("all")
		out, err := listSessions(r, d, all == "1" || all == "true")
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		if own, ok := ownSession(r, d); ok {
			for i := range out {
				out[i].Current = out[i].ID == own.ID
			}
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}

// listSessions reads the sessions in three queries: the sessions, their
// claims, and nothing per row.
func listSessions(r *http.Request, d Deps, withEnded bool) ([]api.Session, error) {
	ctx := r.Context()
	now := d.Now()
	arg := gen.ListSessionsParams{LiveAfter: timefmt.Format(now.Add(-core.SessionLapse))}
	if withEnded {
		arg.WithEnded = 1
		arg.EndedAfter = sql.NullString{String: timefmt.Format(now.Add(-sessionsKeepEnded)), Valid: true}
	}
	rows, err := d.R.ListSessions(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]api.Session, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	claims, err := sessionClaims(r, d, rows)
	if err != nil {
		return nil, err
	}
	for _, s := range rows {
		out = append(out, sessionRowDTO(s, claims[s.ID]))
	}
	markShared(rows, out, arg.LiveAfter)
	return out, nil
}

// sessionClaims is the live claims taken in rows' sessions, by session.
func sessionClaims(r *http.Request, d Deps, rows []gen.ListSessionsRow) (map[string][]string, error) {
	ids := make([]sql.NullString, len(rows))
	for i, s := range rows {
		ids[i] = sql.NullString{String: s.ID, Valid: true}
	}
	cl, err := d.R.ListSessionClaims(r.Context(), gen.ListSessionClaimsParams{Ids: ids, Now: sql.NullString{String: timefmt.Format(d.Now()), Valid: true}})
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, c := range cl {
		out[c.SessionID.String] = append(out[c.SessionID.String], c.ProjectKey+"-"+strconv.FormatInt(c.Number, 10))
	}
	return out, nil
}

// sessionShares is whether two live sessions share work: the same
// worktree, or the same branch of the same repo (core's rule). Twins (two
// bridges under one harness, the same nonzero harness pid) are one harness
// and share nothing with each other.
func sessionShares(a, b gen.ListSessionsRow) bool {
	if a.HarnessPid != 0 && a.HarnessPid == b.HarnessPid {
		return false
	}
	return a.Worktree != "" && a.Worktree == b.Worktree ||
		a.Branch != "" && a.RepoRoot != "" && a.RepoRoot == b.RepoRoot && a.Branch == b.Branch
}

// markShared fills each live session's SharedWith from the live others.
func markShared(rows []gen.ListSessionsRow, out []api.Session, liveAfter string) {
	live := func(s gen.ListSessionsRow) bool { return !s.EndedAt.Valid && s.SeenAt > liveAfter }
	for i, a := range rows {
		if !live(a) {
			continue
		}
		for j, b := range rows {
			if i != j && live(b) && sessionShares(a, b) {
				out[i].SharedWith = append(out[i].SharedWith, b.Name)
			}
		}
	}
}

func sessionRowDTO(s gen.ListSessionsRow, claims []string) api.Session {
	actor := s.ActorName
	if s.ActorDisplayName != "" {
		actor = s.ActorDisplayName
	}
	out := api.Session{
		ID: s.ID, Name: s.Name, Actor: actor, Harness: s.Harness, Model: s.Model,
		Worktree: s.Worktree, Branch: s.Branch, StartedAt: s.StartedAt, SeenAt: s.SeenAt,
		Waiting: s.Waiting, WaitingOn: []string{}, Doing: s.Doing, Claims: claims, SharedWith: []string{},
	}
	if s.ProjectKey != "" {
		k := s.ProjectKey
		out.Project = &k
	}
	if s.EndedAt.Valid {
		e := s.EndedAt.String
		out.EndedAt = &e
	}
	if s.WaitingOn != "" {
		_ = json.Unmarshal([]byte(s.WaitingOn), &out.WaitingOn) // core writes a JSON list of ids
	}
	if out.Claims == nil {
		out.Claims = []string{}
	}
	return out
}

// sessionDTO reads one session as the list shows it (SharedWith empty).
func sessionDTO(r *http.Request, d Deps, id string) (api.Session, error) {
	rows, err := d.R.ListSessions(r.Context(), gen.ListSessionsParams{OnlyID: id})
	if err != nil {
		return api.Session{}, err
	}
	if len(rows) != 1 {
		return api.Session{}, sql.ErrNoRows
	}
	claims, err := sessionClaims(r, d, rows)
	if err != nil {
		return api.Session{}, err
	}
	return sessionRowDTO(rows[0], claims[id]), nil
}

// hookInput is the part of a Claude Code hook's JSON the server reads, plus
// what vaquero session hook adds from the hook's cwd through git (the
// fields starting vq_). Other fields are ignored.
type hookInput struct {
	Event            string `json:"hook_event_name"`
	SessionID        string `json:"session_id"`
	NotificationType string `json:"notification_type"`
	Reason           string `json:"reason"`
	Source           string `json:"source"`
	Worktree         string `json:"vq_worktree"`
	RepoRoot         string `json:"vq_repo_root"`
	Branch           string `json:"vq_branch"`
}

// APISessionHook is POST /api/v1/sessions/hook: a harness hook's JSON,
// passed through by vaquero session hook, with the sender's ancestors in
// Vaquero-Ancestors. It always answers 200 with {matched, context?}: a
// hook must never fail its session, so a refusal is logged at debug and
// answered matched false. SessionStart answers, as context, the live
// sessions sharing the hook's worktree or branch, leaving out the sender's
// own (its harness pid is among the ancestors), whether or not its own
// session has registered yet (ruling Y-R9), when its source is startup or
// resume (or missing); a clear or a compaction gets no context.
//
// A hook finds its session by ancestry, then pins it: the first hook
// matched to a session that carries the harness's session_id records it
// (harness_session, no event), and after that a hook naming another
// session_id doesn't match that session (matched false, and SessionStart
// lists it as sharing). So a harness started from inside an agent's
// session (its Bash tool running a second agent), whose own bridge hasn't
// registered, never marks, ends or hides the outer session. A session with
// no recorded id matches as before. Only hooks pin: the CLI's own-session
// calls (vaquero session doing, a claim's session) keep plain ancestry.
//
// Stop waits for input, a Notification permission_prompt for permission
// and idle_prompt for input, UserPromptSubmit and PostToolUse are busy
// again and mark the session active (ruling Z-R8; none of them changes a
// session waiting on a decision: only a wait sets and clears that), and
// SessionEnd ends the session, except for reason clear or resume (the
// harness goes on, and its bridge with it); the other events and
// notifications change nothing.
func APISessionHook(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var in hookInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			d.Logger.DebugContext(ctx, "session hook unreadable", "err", err)
			api.WriteJSON(w, http.StatusOK, api.HookAnswer{})
			return
		}
		s, matched := ownSession(r, d)
		// pin is the harness session id to record on s, "" for none.
		pin := ""
		if matched {
			s, matched, pin = pinHookSession(r, d, s, strings.TrimSpace(in.SessionID))
		}
		by := apiActor(r).ID
		str := func(v string) *string { return &v }
		// A hook never touches a decision wait on an open decision: only
		// /wait sets and clears it. A mark a wait left naming none (all
		// answered, or a ticket alone) gives way to the hook (VAQ-233).
		st := core.SessionState{KeepDecision: true}
		if pin != "" {
			st.HarnessSession = &pin
		}
		out := api.HookAnswer{Matched: matched}
		if in.Event == "SessionStart" {
			if matched && pin != "" {
				if _, err := d.Core.TouchSession(ctx, by, s.ID, st); err != nil {
					d.Logger.DebugContext(ctx, "session hook pin", "err", err)
				}
			}
			// The note comes once, when the harness starts or resumes: a
			// clear or a compaction carries on in the same session, whose
			// owner already answered it.
			if in.Source == "" || in.Source == "startup" || in.Source == "resume" {
				out.Context = sharedContext(r, d, in, s, matched)
			}
			api.WriteJSON(w, http.StatusOK, out)
			return
		}
		if !matched {
			api.WriteJSON(w, http.StatusOK, out)
			return
		}
		var err error
		touch := func(st core.SessionState) {
			_, err = d.Core.TouchSession(ctx, by, s.ID, st)
		}
		switch in.Event {
		case "Stop":
			st.Waiting = str(core.WaitingInput)
			touch(st)
		case "Notification":
			switch in.NotificationType {
			case "permission_prompt":
				st.Waiting = str(core.WaitingPermission)
			case "idle_prompt":
				st.Waiting = str(core.WaitingInput)
			}
			touch(st)
		case "UserPromptSubmit", "PostToolUse":
			none := []string{}
			st.Waiting, st.WaitingOn, st.Active = str(""), &none, true
			touch(st)
		case "SessionEnd":
			// clear and resume start over in the same harness, whose
			// bridge, and so its session, lives on.
			if in.Reason != "clear" && in.Reason != "resume" {
				err = d.Core.EndSession(ctx, by, s.ID)
			} else if pin != "" {
				touch(st)
			}
		default:
			out.Matched = false
		}
		if err != nil {
			d.Logger.DebugContext(ctx, "session hook refused", "event", clipID(in.Event), "err", err)
			out.Matched = false
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}

// pinHookSession checks a hook's match s against the harness session id
// recorded on it: a hook naming another id (hookID) doesn't match it. It
// answers the match, whether it holds, and the id to record ("" when one
// is recorded already, the hook names none, or the session can't be read).
func pinHookSession(r *http.Request, d Deps, s sessionRef, hookID string) (sessionRef, bool, string) {
	if hookID == "" {
		return s, true, ""
	}
	row, err := d.R.GetSession(r.Context(), s.ID)
	if err != nil {
		return s, true, ""
	}
	switch row.HarnessSession {
	case "":
		// Z-R3: a hook from a deep ancestor (a nested harness's) matches but
		// never claims the session's id.
		if s.Depth > 1 {
			return s, true, ""
		}
		return s, true, hookID
	case hookID:
		return s, true, ""
	}
	return sessionRef{}, false, ""
}

// sharedContext is SessionStart's context: one line per other live session
// sharing the hook's worktree, or its branch of the same repo, then the one
// instruction (ruling Y-R9). "" when none shares, or the place is unusable.
// Only the sender's own session (own, the one its ancestors resolve to:
// the newest at the nearest ancestor) and own's twins (the same harness
// pid) are left out, so an outer harness the sender was started from still
// shows. Without Vaquero-Ancestors there is no context at all: the sender's
// own session can't be told apart, and a false pause is worse than a
// missed one (ancestry is unreadable only off macOS and Linux).
func sharedContext(r *http.Request, d Deps, in hookInput, own sessionRef, matched bool) string {
	if _, ok := requestAncestors(r, d); !ok {
		return ""
	}
	clean := func(p string) string {
		if p == "" || !filepath.IsAbs(p) || strings.ContainsAny(p, "\x00\n\r") {
			return ""
		}
		return filepath.Clean(p)
	}
	worktree, root := clean(in.Worktree), clean(in.RepoRoot)
	branch := strings.TrimSpace(in.Branch)
	if strings.ContainsAny(branch, "\x00\n\r") {
		branch = ""
	}
	if worktree == "" && (branch == "" || root == "") {
		return ""
	}
	rows, err := d.R.ListSharingSessions(r.Context(), gen.ListSharingSessionsParams{
		LiveAfter: sessionLiveAfter(d), Worktree: worktree, Branch: branch, RepoRoot: root,
	})
	if err != nil {
		d.Logger.DebugContext(r.Context(), "session hook shared", "err", err)
		return ""
	}
	var others []gen.Session
	for _, s := range rows {
		if matched && (s.ID == own.ID || own.PID > 0 && s.HarnessPid == own.PID) {
			continue // the sender's own session, and its twins
		}
		others = append(others, s)
	}
	if len(others) == 0 {
		return ""
	}
	holds := sessionHolds(r.Context(), d, others)
	var lines []string
	for _, s := range others {
		lines = append(lines, sharedLine(s.Name, s.Branch, s.Worktree, holds[s.ID]))
	}
	return "Vaquero: another live session shares this work.\n" + strings.Join(lines, "\n") +
		"\nBefore you claim a ticket, edit files or create a branch, stop and ask the owner in the terminal: continue or stop? Quote the line above about that session in your question."
}

// sharedLine says where a sharing session is and what it holds.
func sharedLine(name, branch, worktree, holds string) string {
	where := name + " is in " + worktree
	switch {
	case branch != "" && worktree != "":
		where = name + " is on branch " + branch + " in " + worktree
	case branch != "":
		where = name + " is on branch " + branch
	}
	return where + ": " + holds + "."
}
