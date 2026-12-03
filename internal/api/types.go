package api

import "strings"

// The API's objects. Tickets are named by key ("VAQ-12"); internal ids
// appear only where an object has no key (comments and links), so they can
// be edited or removed.

type Project struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Archived    bool   `json:"archived"`
	OpenCount   int64  `json:"open_count"`
	// NextNumber is the number the project's next new ticket gets.
	NextNumber int64 `json:"next_number"`
	// Workflow is the agent workflow switch. TierMap is the project's
	// effective tier map, harness → tier → model: its own, else the
	// default.
	Workflow bool                         `json:"workflow"`
	TierMap  map[string]map[string]string `json:"tier_map"`
	// Icon is how the project is drawn: its monogram, a glyph, or an
	// uploaded image served at URL.
	Icon *ProjectIcon `json:"icon,omitempty"`
	// Links are the project's links to other projects (VAQ-119), both
	// ends: what it depends on, what depends on it, what it relates to.
	Links []ProjectLink `json:"links"`
	// Repo is the project's repository, present only when a repo path is
	// set (VAQ-136).
	Repo *ProjectRepo `json:"repo,omitempty"`
}

// ProjectRepo is a project's repository settings. Remote is the setting
// ("" means origin when the repo has it); RemoteURL is the remote's URL
// with any credentials removed, "" when there is no remote. FetchMinutes is
// 0 for never. LastFetchAt is when the repo was last fetched, when known;
// LastFetchError is why this server's last fetch failed (git's first line),
// at LastFetchErrorAt, and is absent after a good one or after a restart.
// Available is false when git is missing or the repo can't be opened now.
type ProjectRepo struct {
	Path         string  `json:"path"`
	MainBranch   string  `json:"main_branch"`
	Remote       string  `json:"remote"`
	RemoteURL    string  `json:"remote_url"`
	FetchMinutes int64   `json:"fetch_minutes"`
	LastFetchAt  *string `json:"last_fetch_at,omitempty"`
	Available    bool    `json:"available"`

	LastFetchError   string  `json:"last_fetch_error,omitempty"`
	LastFetchErrorAt *string `json:"last_fetch_error_at,omitempty"`
}

// ProjectLink is one of a project's links as that project sees it. Kind
// is "depends on" or "relates"; Direction "out" (this project depends on
// or relates to Key) or "in" (Key depends on or relates to this one);
// Key and Name are the other project's. ID removes it.
type ProjectLink struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Direction string `json:"direction"`
	Key       string `json:"key"`
	Name      string `json:"name"`
}

// ProjectIcon is a project's icon. Kind is monogram, glyph or image; Glyph
// names the glyph (kind glyph only) and URL is the image's address (kind
// image only).
type ProjectIcon struct {
	Kind  string `json:"kind"`
	Glyph string `json:"glyph,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Profile is the owner's profile (VAQ-149): Name the actor's name, its
// identity ("Owner"); DisplayName what the owner chose ("" for none); and
// ShownName what every answer and page shows. Avatar is the uploaded image,
// null when the monogram shows.
type Profile struct {
	Name        string         `json:"name"`
	DisplayName string         `json:"display_name"`
	Shown       string         `json:"shown_name"`
	Avatar      *ProfileAvatar `json:"avatar"`
}

// ProfileAvatar is an uploaded avatar: its address and etag.
type ProfileAvatar struct {
	URL  string `json:"url"`
	Etag string `json:"etag"`
}

type Status struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Position int64  `json:"position"`
	// TicketCount is how many tickets have this status.
	TicketCount int64 `json:"ticket_count"`
}

// Tag is one of a project's tags: a tag is shared by every project, so
// TicketCount counts only this project's tickets that carry it.
type Tag struct {
	Name        string `json:"name"`
	TicketCount int64  `json:"ticket_count"`
}

type Milestone struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	DueOn       string `json:"due_on,omitempty"`
	Closed      bool   `json:"closed"`
	Done        int64  `json:"done"`
	Total       int64  `json:"total"`
}

type TicketSummary struct {
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	Category string   `json:"category"`
	Priority int64    `json:"priority"`
	Assignee string   `json:"assignee,omitempty"`
	Tags     []string `json:"tags"`
	Ready    bool     `json:"ready"`
	Version  int64    `json:"version"`
	// ClaimedBy and ClaimExpiresAt are set while a claim is held.
	ClaimedBy      string `json:"claimed_by,omitempty"`
	ClaimExpiresAt string `json:"claim_expires_at,omitempty"`
	// Tier is the execution tier, absent when unset. On a summary it is
	// given only when the project's agent workflow is on; a full Ticket
	// gives it always (Ticket.Tier).
	Tier string `json:"tier,omitempty"`
	// Readiness is the agent workflow's gate, given only when the
	// project's workflow is on: on every full ticket, and on the summary
	// of a todo ticket. Ready above is then the board's rule and this one.
	Readiness *Readiness `json:"readiness,omitempty"`
	// Run is the name of the ticket's newest run (VAQ-137), absent when
	// it is in none.
	Run string `json:"run,omitempty"`
	// Criteria counts the ticket's acceptance criteria (VAQ-331): how many
	// are met or waived of how many. Absent when it has none.
	Criteria *CriteriaCount `json:"criteria,omitempty"`
}

// CriteriaCount is a ticket's acceptance criteria in two numbers: done
// (met or waived) and total, removed ones left out.
type CriteriaCount struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

// Criterion is one acceptance criterion of a ticket (VAQ-331), as GET
// /api/v1/tickets/{ticket}/criteria lists it.
type Criterion struct {
	Number int64  `json:"number"`
	Key    string `json:"key"` // "AC-3"
	Text   string `json:"text"`
	Form   string `json:"form"`  // line or gwt
	State  string `json:"state"` // open, met or waived
	// Evidence is what it was marked with, oldest first.
	Evidence  []EvidenceItem `json:"evidence"`
	UpdatedBy string         `json:"updated_by"`
	UpdatedAt string         `json:"updated_at"`
}

// EvidenceItem is one piece of a criterion's evidence. Checked is worked
// out on read: a test whose file on main names it, a commit on main, a
// decision answered Approve, any note. Check says why it isn't checked
// ("Not on main yet."); unchecked evidence still counts.
type EvidenceItem struct {
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	By      string `json:"by"`
	At      string `json:"at"`
	Checked bool   `json:"checked"`
	Check   string `json:"check,omitempty"`
}

// Readiness says whether a ticket passes the agent workflow's gate: a
// todo with a current plan approval. Reasons holds the one reason it
// isn't, phrased as what to do; it is empty when Ready, and for a ticket
// that isn't a todo. Action is "ask" or "ask_again" (a plan approval),
// absent when ready or when its files can't be checked for any reason but
// a changed repo setting (then "ask_again"); Epic is the key of
// the ancestor to ask on, absent when the ticket itself is. Files is how
// the ticket's repo files stand against its approval's pins, by path;
// absent when it has none.
type Readiness struct {
	Ready   bool     `json:"ready"`
	Reasons []string `json:"reasons"`
	Action  string   `json:"action,omitempty"`
	Epic    string   `json:"epic,omitempty"`
	// DecisionID is the held approval to press Go on, given only with
	// action go.
	DecisionID string          `json:"decision_id,omitempty"`
	Files      []ReadinessFile `json:"files,omitempty"`
}

// ReadinessFile is one repo file against an approval's pins: State is
// unchanged, changed, renamed (Now is the path on main), gone (not on main
// any more, or no longer referenced), added (referenced since the
// approval, so not pinned) or unchecked (the repo couldn't be read).
type ReadinessFile struct {
	Path  string `json:"path"`
	State string `json:"state"`
	Now   string `json:"now,omitempty"`
}

type Ticket struct {
	TicketSummary
	Body      string `json:"body"`
	Parent    string `json:"parent,omitempty"`
	Milestone string `json:"milestone,omitempty"`
	// Tier is the execution tier (design, light, standard or heavy) and
	// Model an exact model for it; both absent when unset. Tier here
	// shadows TicketSummary.Tier, so a full ticket gives it always.
	Tier        string          `json:"tier,omitempty"`
	Model       string          `json:"model,omitempty"`
	SubTickets  []TicketSummary `json:"sub_tickets"`
	Links       []Link          `json:"links"`
	Comments    []Comment       `json:"comments"`
	Attachments []Attachment    `json:"attachments"`
	// References are the ticket's typed references (VAQ-136); absent when
	// it has none.
	References []Ref `json:"references,omitempty"`
	// FormerKeys are the keys the ticket had before it moved to another
	// project, each still leading to it; absent when it never moved.
	FormerKeys []string `json:"former_keys,omitempty"`
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
	// Warning is set on a write's answer when someone other than the
	// caller holds a claim on the ticket: "Claimed by bot until 12:15
	// UTC." Claims are advisory, so the write went through.
	Warning string `json:"warning,omitempty"`
}

// TicketBrief is the short answer to a write (?view=summary): the
// ticket's state after it, and for a new comment the comment's id.
type TicketBrief struct {
	ID             string `json:"id,omitempty"` // the new comment's, for a comment
	Key            string `json:"key"`
	Status         string `json:"status"`
	Category       string `json:"category"`
	Version        int64  `json:"version"`
	Assignee       string `json:"assignee,omitempty"`
	ClaimedBy      string `json:"claimed_by,omitempty"`
	ClaimExpiresAt string `json:"claim_expires_at,omitempty"`
	Warning        string `json:"warning,omitempty"` // as on Ticket
}

// BulkResult is one item's outcome in POST /api/v1/tickets/bulk: the
// ticket's status and version as the item left it (absent when the key
// names no ticket), and on a failure the refusal and the actions it
// skipped.
type BulkResult struct {
	Key     string   `json:"key"`
	OK      bool     `json:"ok"`
	Status  string   `json:"status,omitempty"`
	Version int64    `json:"version,omitempty"`
	Error   *Failure `json:"error,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	// Warning is set when someone other than the caller holds a claim on
	// the ticket (claims are advisory; the item still ran).
	Warning string `json:"warning,omitempty"`
}

// BulkAnswer is POST /api/v1/tickets/bulk's answer, one result per item
// in request order.
type BulkAnswer struct {
	Items []BulkResult `json:"items"`
}

type Link struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`      // blocks, relates, duplicates
	Direction string `json:"direction"` // out: this ticket → key; in: key → this ticket
	Key       string `json:"key"`
	Title     string `json:"title"`
	Warning   string `json:"warning,omitempty"` // on a new link's answer, as on Ticket
}

// Snapshot is a database snapshot just taken (POST /api/v1/backups/snapshot):
// its file name in the backups directory, its kind and its size in bytes.
type Snapshot struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
}

// Ref is a ticket's reference to a repo file or a URL. Target is a repo
// path (in the ticket's project's repository) or an http(s) URL; Anchor
// and Label are given only when set.
type Ref struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // requirement, design, plan, spec, other
	Target  string `json:"target"`
	Anchor  string `json:"anchor,omitempty"`
	Label   string `json:"label,omitempty"`
	Warning string `json:"warning,omitempty"` // on a new reference's answer, as on Ticket
}

// File is a repo file at a revision (GET /api/v1/projects/{key}/files/*).
// At is the revision as asked, the main branch's name when none was.
// Text is left out when the file is TooLarge (over 512 KiB) or Binary
// (it has a NUL byte or isn't UTF-8). Markdown says the file view renders
// it as Markdown (a .md or .markdown name).
type File struct {
	Path     string  `json:"path"`
	At       string  `json:"at"`
	Blob     string  `json:"blob"`
	Size     int64   `json:"size"`
	Text     *string `json:"text,omitempty"`
	TooLarge bool    `json:"too_large"`
	Binary   bool    `json:"binary,omitempty"`
	Markdown bool    `json:"markdown"`
}

// Commit is one commit on main. At is its author date.
type Commit struct {
	Hash    string `json:"hash"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	At      string `json:"at"`
}

// Diffstat is the lines a set of commits added and removed and the files
// they touched.
type Diffstat struct {
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
	Files   []string `json:"files"`
}

// TicketCommits is GET /api/v1/tickets/{ticket}/commits: the commits on
// main whose message names the ticket, newest first, their diffstat, and
// Released, the first version tag that contains the newest of them.
type TicketCommits struct {
	Commits  []Commit `json:"commits"`
	Diffstat Diffstat `json:"diffstat"`
	Released string   `json:"released,omitempty"`
}

// BranchStatus is a local branch against its remote-tracking branch, as of
// the last fetch: the commits it has that the remote hasn't (Ahead) and the
// reverse. Tracked is false when the remote has no such branch.
type BranchStatus struct {
	Name    string `json:"name,omitempty"`
	Ahead   int    `json:"ahead"`
	Behind  int    `json:"behind"`
	Tracked bool   `json:"tracked"`
}

// RepoStatus is GET /api/v1/projects/{key}/repo/status, read without any
// network: main against the remote, and the local branches that aren't
// pushed (no remote-tracking branch, or ahead of it), at most 50.
type RepoStatus struct {
	Main             BranchStatus   `json:"main"`
	UnpushedBranches []BranchStatus `json:"unpushed_branches"`
	LastFetchAt      *string        `json:"last_fetch_at,omitempty"`
	// LastFetchError is why the last fetch failed, as ProjectRepo's.
	LastFetchError   string  `json:"last_fetch_error,omitempty"`
	LastFetchErrorAt *string `json:"last_fetch_error_at,omitempty"`
}

// FetchResult is POST /api/v1/projects/{key}/repo/fetch: the last
// successful fetch (null when there has been none) and, when this one
// failed, why (git's first line). The answer is 200 either way: a failed
// fetch is data.
type FetchResult struct {
	LastFetchAt *string `json:"last_fetch_at"`
	Error       string  `json:"error,omitempty"`
}

type Comment struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	// On a comment write's answer only: the claim on its ticket, and the
	// warning as on Ticket.
	ClaimedBy      string `json:"claimed_by,omitempty"`
	ClaimExpiresAt string `json:"claim_expires_at,omitempty"`
	Warning        string `json:"warning,omitempty"`
}

// WorkLogEntry is one entry of a ticket's work log (VAQ-182): what was done,
// by whom (as core.ActorName shows them) and when. Next marks a next line
// (VAQ-346): what comes next rather than what was done. Warning is set
// only on a write's answer, as on Comment.
type WorkLogEntry struct {
	ID      string `json:"id"`
	Ticket  string `json:"ticket"`
	Author  string `json:"author"`
	Body    string `json:"body"`
	At      string `json:"at"`
	Next    bool   `json:"next,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// WorkLog is GET /tickets/{ticket}/work-log: the entries, newest first.
type WorkLog struct {
	Entries []WorkLogEntry `json:"entries"`
}

// Plan is a ticket's plan at one revision: the current one from GET and
// PUT /tickets/{ticket}/plan, an earlier one from .../plan/revisions/{n}.
// UpdatedBy and UpdatedAt are who wrote that revision, and when.
type Plan struct {
	Ticket    string `json:"ticket"`
	Revision  int64  `json:"revision"`
	Body      string `json:"body"`
	UpdatedBy string `json:"updated_by"`
	UpdatedAt string `json:"updated_at"`
}

// Brief is a project's brief at one revision (VAQ-344): the current one
// from GET and PUT /projects/{key}/brief, an earlier one with ?revision=N.
// UpdatedBy and UpdatedAt are who wrote that revision, and when.
type Brief struct {
	Project   string `json:"project"`
	Revision  int64  `json:"revision"`
	Body      string `json:"body"`
	UpdatedBy string `json:"updated_by"`
	UpdatedAt string `json:"updated_at"`
}

// Decision is a question for the owner, a ruling an agent (or the owner)
// made, or an approval of a plan, a merge or a release. Tickets are keys;
// people are names. Answered is "direct" when the owner answered without an
// agent, "relayed" when RelayedBy recorded the owner's answer, quoting
// Words. Approves is an approval's approving option, its Approve label as
// spelled. Approvals are the pins a plan approval recorded, one per ticket.
type Decision struct {
	ID      string   `json:"id"`
	Project string   `json:"project"`
	Tickets []string `json:"tickets"`
	Run     string   `json:"run,omitempty"`
	// Head is a merge approval's pinned branch head, Tag a release
	// approval's version tag and Runs the runs it covers (VAQ-137).
	Head           string             `json:"head,omitempty"`
	Tag            string             `json:"tag,omitempty"`
	Runs           []string           `json:"runs,omitempty"`
	Kind           string             `json:"kind"`
	Subject        string             `json:"subject,omitempty"`
	Question       string             `json:"question"`
	Options        []DecisionOption   `json:"options"`
	Approves       string             `json:"approves,omitempty"`
	Recommended    string             `json:"recommended"`
	Recommendation string             `json:"recommendation,omitempty"`
	Why            string             `json:"why,omitempty"`
	State          string             `json:"state"`
	Answer         string             `json:"answer,omitempty"`
	Note           string             `json:"note,omitempty"`
	AnsweredBy     string             `json:"answered_by,omitempty"`
	AnsweredAt     string             `json:"answered_at,omitempty"`
	Answered       string             `json:"answered,omitempty"`
	RelayedBy      string             `json:"relayed_by,omitempty"`
	Words          string             `json:"words,omitempty"`
	AskedBy        string             `json:"asked_by"`
	AskedAt        string             `json:"asked_at"`
	Approvals      []DecisionApproval `json:"approvals,omitempty"`
	// Held says the answer is on hold (VAQ-222): its step waits for Go.
	Held bool `json:"held,omitempty"`
	// Step, with the workflow on, says whether answering moves something
	// on (the pair, move on or hold, applies) and where to. Absent with
	// the workflow off, on a ruling and on an assumption.
	Step *DecisionStep `json:"step,omitempty"`
	// Asked is, for a plan approval, what each ticket was asked about: its
	// plan revision, its epic and its sub-tickets then. An Approve covers
	// exactly these, and is refused if any changed since.
	Asked []DecisionAsked `json:"asked,omitempty"`
	// Basis is "assumed" for an assumption (a question nobody was asked,
	// confirmed or changed by answering it) and "found" for a ruling
	// recording a decision found elsewhere; Source says where (VAQ-345).
	Basis  string `json:"basis,omitempty"`
	Source string `json:"source,omitempty"`
}

// TrailEntry is one entry of a project's trail (VAQ-345), from GET
// /projects/{key}/trail. Kind is "decided" (answered by a person, or a
// decision found elsewhere: basis "found", with its Source), "called" (a
// ruling an agent made), "assumed" (an assumption not yet confirmed or
// changed; once answered it is decided, keeping basis "assumed") or
// "brief" (a revision of the brief: Revision, By). At is when: answered,
// asked while open, or the revision's. A decision's entry names it by id,
// with its kind, question, answer (none while assumed), who asked, who
// answered and who relayed the answer.
type TrailEntry struct {
	Kind         string   `json:"kind"`
	At           string   `json:"at"`
	Decision     string   `json:"decision,omitempty"`
	DecisionKind string   `json:"decision_kind,omitempty"`
	Subject      string   `json:"subject,omitempty"`
	Tickets      []string `json:"tickets,omitempty"`
	Question     string   `json:"question,omitempty"`
	Answer       string   `json:"answer,omitempty"`
	Basis        string   `json:"basis,omitempty"`
	Source       string   `json:"source,omitempty"`
	AskedBy      string   `json:"asked_by,omitempty"`
	AnsweredBy   string   `json:"answered_by,omitempty"`
	RelayedBy    string   `json:"relayed_by,omitempty"`
	Revision     int64    `json:"revision,omitempty"`
	By           string   `json:"by,omitempty"`
}

// Stopped is GET /projects/{key}/stopped (VAQ-346): where a project's work
// stopped, read from stored facts. LastEvent is the project's newest
// event ("" for none) and Idle says none came for three days. InProgress
// is the in-progress tickets, each with its last work log entry and its
// next line; Next the first three ready tickets; Questions the open
// questions, assumptions left out, with the first few in FirstQuestions;
// Assumed the assumptions nobody has confirmed. Runs is the unmerged runs;
// GitNote says why none carries a commit count when the repository was
// wanted and couldn't be read.
type Stopped struct {
	Project        string            `json:"project"`
	At             string            `json:"at"`
	LastEvent      string            `json:"last_event"`
	Idle           bool              `json:"idle"`
	InProgress     []StoppedTicket   `json:"in_progress"`
	Next           []StoppedTicket   `json:"next"`
	Questions      int64             `json:"questions"`
	FirstQuestions []StoppedQuestion `json:"first_questions"`
	Assumed        int64             `json:"assumed"`
	Runs           []StoppedRun      `json:"runs"`
	GitNote        string            `json:"git_note,omitempty"`
}

// StoppedTicket is a ticket where it stopped: for one in progress, its
// newest work log entry (Last) and its newest next line (NextLine), each
// in one line.
type StoppedTicket struct {
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	Last     *LogLine `json:"last,omitempty"`
	NextLine *LogLine `json:"next_line,omitempty"`
}

// LogLine is a work log entry's first line, who wrote it and when.
type LogLine struct {
	Text string `json:"text"`
	By   string `json:"by"`
	At   string `json:"at"`
}

// StoppedQuestion is an open question: its id and first line.
type StoppedQuestion struct {
	ID       string `json:"id"`
	Question string `json:"question"`
}

// StoppedRun is an unmerged run: its name and branch; its commits past
// main as the server's clone counted them at CountedAt (CommitsPastMain is
// nil when not counted, and Problem says why when the count failed); and
// the last head Vaquero recorded for it, a merge approval's pin, with when
// (both "" for none).
type StoppedRun struct {
	Name            string `json:"name"`
	Branch          string `json:"branch"`
	CommitsPastMain *int   `json:"commits_past_main,omitempty"`
	CountedAt       string `json:"counted_at,omitempty"`
	Problem         string `json:"problem,omitempty"`
	Head            string `json:"head,omitempty"`
	HeadAt          string `json:"head_at,omitempty"`
}

// DecisionStep is a decision's move-on step: Applies when answering it
// can move on or be held, Label where moving on goes ("move to Todo",
// "build it", "merge", "release").
type DecisionStep struct {
	Applies bool   `json:"applies"`
	Label   string `json:"label,omitempty"`
}

// DecisionAsked is one plan-approval ticket as asked: Parent is its epic's
// key (absent for none), Children its sub-tickets, by key and title. A
// ticket deleted since is left out.
type DecisionAsked struct {
	Ticket       string         `json:"ticket"`
	PlanRevision int64          `json:"plan_revision"`
	Parent       string         `json:"parent,omitempty"`
	Children     []DecisionItem `json:"children"`
}

// DecisionItem is a ticket a decision names, by key and title.
type DecisionItem struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// DecisionOption is one answer a decision offers, and what it costs.
type DecisionOption struct {
	Label    string `json:"label"`
	Tradeoff string `json:"tradeoff,omitempty"`
}

// DecisionApproval is one ticket's approval: its requirement's hash and the
// plan revision approved (0: none), as they stood when approved.
type DecisionApproval struct {
	Ticket          string `json:"ticket"`
	RequirementHash string `json:"requirement_hash"`
	PlanRevision    int64  `json:"plan_revision"`
	At              string `json:"at"`
}

// Attachment is a file on a ticket. URL is the address of its bytes on the
// server, as a ticket body or comment refers to it.
type Attachment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	UploadedBy  string `json:"uploaded_by"`
	CreatedAt   string `json:"created_at"`
	URL         string `json:"url"`
	Warning     string `json:"warning,omitempty"` // on an upload's answer, as on Ticket
}

// inlineTypes are the sniffed types a server shows in the page; every
// other file is a download.
var inlineTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// IsInlineType reports whether a stored content type is served inline
// (PNG, JPEG, GIF, WebP) rather than as a download.
func IsInlineType(contentType string) bool {
	t, _, _ := strings.Cut(contentType, ";")
	return inlineTypes[strings.TrimSpace(t)]
}

// Markdown is the reference a ticket body or comment uses for the file: an
// image for an inline type, otherwise a link.
func (a Attachment) Markdown() string {
	label := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(a.Name)
	ref := "[" + label + "](" + a.URL + ")"
	if IsInlineType(a.ContentType) {
		return "!" + ref
	}
	return ref
}

type Event struct {
	Seq     int64          `json:"seq"`
	At      string         `json:"at"`
	Actor   string         `json:"actor"`
	Kind    string         `json:"kind"`
	Project string         `json:"project,omitempty"`
	Ticket  string         `json:"ticket,omitempty"`
	Text    string         `json:"text"` // the activity page's wording
	Payload map[string]any `json:"payload"`
	// Meta is where the change came from, as reported (surface, client,
	// harness, model, run); left out for an event with none.
	Meta map[string]string `json:"meta,omitempty"`
}

type SearchHit struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Snippet string `json:"snippet"` // [ and ] around the matched words
}

type Token struct {
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	Actor      string `json:"actor"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	Revoked    bool   `json:"revoked"`
	Token      string `json:"token,omitempty"` // only in the answer that creates it
}

// WaitAnswer is GET /api/v1/wait's answer (run Y, VAQ-231). Done says
// every condition asked for holds: each named decision is no longer open,
// the ready ticket is ready, and for_me found a change. Seq is the newest
// event sequence the answer was checked against: pass it as since to wait
// for what comes after. Decisions are the named ones, in the order named;
// Tickets the ready one; Changed, with for_me, the caller's decisions
// answered, withdrawn or resumed since. Note, when not done, says to wait
// again.
type WaitAnswer struct {
	Done      bool         `json:"done"`
	Seq       int64        `json:"seq"`
	Decisions []Decision   `json:"decisions"`
	Tickets   []WaitTicket `json:"tickets"`
	Changed   []Decision   `json:"changed"`
	Note      string       `json:"note,omitempty"`
}

// WaitTicket is a ticket wait watches: Ready as the ready list reads it
// (the board's rule, and readiness with the workflow on), and the
// readiness itself with the workflow on.
type WaitTicket struct {
	Key       string     `json:"key"`
	Ready     bool       `json:"ready"`
	Readiness *Readiness `json:"readiness,omitempty"`
}

// Run is a named set of a project's tickets worked on one branch and
// merged together (VAQ-137). State is working, in_review, merged or
// released. Head is the merged commit once merged, else the head a merge
// approval pinned. Note and GitProblem come from git: the first says an
// approved head isn't in main yet, the second why git couldn't be read
// ("Can't check the branch: why."); both are absent on a list that
// didn't ask git. Decisions are the ids of every decision naming the run,
// on GET of one run.
type Run struct {
	Name       string      `json:"name"`
	Project    string      `json:"project"`
	Branch     string      `json:"branch"`
	State      string      `json:"state"`
	Tickets    []RunTicket `json:"tickets"`
	Head       string      `json:"head,omitempty"`
	Note       string      `json:"note,omitempty"`
	GitProblem string      `json:"git_problem,omitempty"`
	Decisions  []string    `json:"decisions,omitempty"`
	CreatedBy  string      `json:"created_by"`
	CreatedAt  string      `json:"created_at"`
}

// RunTicket is one of a run's tickets: its key now, its status, the tier
// it was planned at and the models its events report since the run was
// made (absent for none).
type RunTicket struct {
	Key    string   `json:"key"`
	Title  string   `json:"title"`
	Status string   `json:"status"`
	Tier   string   `json:"tier,omitempty"`
	Models []string `json:"models,omitempty"`
}

// Runs is GET /projects/{key}/runs' answer.
type Runs struct {
	Runs []Run `json:"runs"`
}

// Audit is a record that an audit of one kind ran on a project (VAQ-105):
// who recorded it, the commit it looked at and the tickets it filed, each
// by its key now (a ticket deleted since is gone from the list).
type Audit struct {
	ID      string   `json:"id"`
	Project string   `json:"project"`
	Kind    string   `json:"kind"`
	At      string   `json:"at"`
	By      string   `json:"by"`
	Commit  string   `json:"commit,omitempty"`
	Note    string   `json:"note,omitempty"`
	Tickets []string `json:"tickets"`
}

// AuditKind is one kind's latest record, null for a kind that never ran.
// DaysSince is whole UTC days since it and RunsMergedSince the project's
// runs merged after it; both are absent for a kind that never ran.
type AuditKind struct {
	Kind            string `json:"kind"`
	Last            *Audit `json:"last"`
	DaysSince       *int   `json:"days_since,omitempty"`
	RunsMergedSince *int   `json:"runs_merged_since,omitempty"`
}

// Audits is GET /projects/{key}/audits' answer: the four kinds in order,
// and with ?kind=K that kind's records newest first as History (absent
// when it has none).
type Audits struct {
	Kinds   []AuditKind `json:"kinds"`
	History []Audit     `json:"history,omitempty"`
}
