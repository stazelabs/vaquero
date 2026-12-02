package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/middleware"
)

// The tools' arguments. A field without omitempty is required; the
// jsonschema tag is the argument's description.
type (
	noArgs struct{}

	keyArgs struct {
		Key string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
	}

	listTicketsArgs struct {
		Project string `json:"project" jsonschema:"The project's key, such as VAQ."`
		Status  string `json:"status,omitempty" jsonschema:"Only tickets in this status, by name, such as In progress."`
		Tag     string `json:"tag,omitempty" jsonschema:"Only tickets with this tag."`
		Mine    bool   `json:"mine,omitempty" jsonschema:"Only tickets assigned to you."`
		Open    bool   `json:"open,omitempty" jsonschema:"Leave out done and cancelled tickets."`
		Limit   int64  `json:"limit,omitempty" jsonschema:"At most this many, up to 500."`
	}

	readyArgs struct {
		Project string `json:"project,omitempty" jsonschema:"Only this project's ready tickets, by key. Leave it out for every project."`
		Limit   int64  `json:"limit,omitempty" jsonschema:"At most this many, up to 500. Leave it out for 50."`
		Work    string `json:"work,omitempty" jsonschema:"build (the default): tickets ready to build. plan: tickets that need a plan, oldest change first; planning takes no claim."`
	}

	searchArgs struct {
		Query string `json:"query" jsonschema:"The words to find in ticket titles, descriptions and comments."`
	}

	activityArgs struct {
		After   int64    `json:"after,omitempty" jsonschema:"Only changes after this sequence number: pass the last seq you saw."`
		Newest  int64    `json:"newest,omitempty" jsonschema:"The newest this many changes, oldest of them first."`
		Before  int64    `json:"before,omitempty" jsonschema:"Only changes before this sequence number: the page below it, oldest first. Not with after."`
		Project string   `json:"project,omitempty" jsonschema:"Only this project's changes, by key."`
		Who     string   `json:"who,omitempty" jsonschema:"owner (people), agents, or agent:NAME."`
		Kind    []string `json:"kind,omitempty" jsonschema:"Kinds of change: tickets, comments, work-log, attachments, links, claims, decisions, runs, sessions, settings, access, reorders."`
		Ticket  string   `json:"ticket,omitempty" jsonschema:"A ticket's whole history, by key (an old key works)."`
		From    string   `json:"from,omitempty" jsonschema:"From this day, YYYY-MM-DD in UTC."`
		To      string   `json:"to,omitempty" jsonschema:"To this day, YYYY-MM-DD in UTC, inclusive."`
	}

	createArgs struct {
		Project   string   `json:"project" jsonschema:"The project's key, such as VAQ."`
		Title     string   `json:"title" jsonschema:"The ticket's title."`
		Body      string   `json:"body,omitempty" jsonschema:"The description, in Markdown."`
		Status    string   `json:"status,omitempty" jsonschema:"A status name; the project's first todo status if left out."`
		Priority  int64    `json:"priority,omitempty" jsonschema:"0 none, 1 urgent, 2 high, 3 medium, 4 low."`
		Assignee  string   `json:"assignee,omitempty" jsonschema:"Who to assign it to, by name."`
		Milestone string   `json:"milestone,omitempty" jsonschema:"A milestone, by name."`
		Parent    string   `json:"parent,omitempty" jsonschema:"The parent ticket's key, making this a sub-ticket."`
		Tags      []string `json:"tags,omitempty" jsonschema:"Tags; new ones are created."`
		Tier      string   `json:"tier,omitempty" jsonschema:"The execution tier: design, light, standard or heavy."`
		Model     string   `json:"model,omitempty" jsonschema:"An exact model for the work, overriding the project's tier map."`
	}

	updateArgs struct {
		Key string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		fieldArgs
		Version int64  `json:"version,omitempty" jsonschema:"The version you read; the update is refused if the ticket changed since."`
		View    string `json:"view,omitempty" jsonschema:"summary for a short answer: key, status, category, version, assignee and claim. Leave it out for the whole ticket."`
	}

	// fieldArgs are a ticket's fields to change, in update_ticket and in a
	// bulk_update item's update.
	fieldArgs struct {
		Title      *string  `json:"title,omitempty" jsonschema:"A new title."`
		Body       *string  `json:"body,omitempty" jsonschema:"A new description, in Markdown."`
		Status     *string  `json:"status,omitempty" jsonschema:"A status name."`
		Priority   *int64   `json:"priority,omitempty" jsonschema:"0 none, 1 urgent, 2 high, 3 medium, 4 low."`
		Assignee   *string  `json:"assignee,omitempty" jsonschema:"Who to assign it to, by name; an empty string clears it."`
		Milestone  *string  `json:"milestone,omitempty" jsonschema:"A milestone, by name; an empty string clears it."`
		Parent     *string  `json:"parent,omitempty" jsonschema:"The parent ticket's key; an empty string clears it."`
		Tier       *string  `json:"tier,omitempty" jsonschema:"The execution tier: design, light, standard or heavy; an empty string clears it."`
		Model      *string  `json:"model,omitempty" jsonschema:"An exact model for the work, overriding the project's tier map; an empty string clears it."`
		Tags       []string `json:"tags,omitempty" jsonschema:"Replace every tag with these."`
		AddTags    []string `json:"add_tags,omitempty" jsonschema:"Tags to add."`
		RemoveTags []string `json:"remove_tags,omitempty" jsonschema:"Tags to remove."`
	}

	bulkArgs struct {
		Items []bulkItemArgs `json:"items" jsonschema:"1 to 100 items, run in order; each stands alone, so one refused item doesn't stop the others."`
	}

	bulkItemArgs struct {
		Key       string              `json:"key" jsonschema:"The ticket's key, such as VAQ-12. A key may appear in more than one item."`
		Version   int64               `json:"version,omitempty" jsonschema:"The version you read: if the ticket changed since, nothing in the item runs. Needs an update."`
		Project   string              `json:"project,omitempty" jsonschema:"Another project's key: move the ticket there first, with its sub-tickets; it takes a new key, and its old key keeps leading to it. The rest of the item then names that project's statuses and milestones."`
		Claim     *claimArgs          `json:"claim,omitempty" jsonschema:"Claim the ticket: {} for 15 minutes. Not with heartbeat."`
		Heartbeat *claimArgs          `json:"heartbeat,omitempty" jsonschema:"Renew your claim from now, without changing the version: {} for 15 minutes."`
		Update    *fieldArgs          `json:"update,omitempty" jsonschema:"Fields to change, as update_ticket takes them."`
		Criteria  []bulkCriterionArgs `json:"criteria,omitempty" jsonschema:"Acceptance criteria to mark, after the update and before the move, each as update_criterion takes it: {criterion, state, evidence, note}."`
		Comment   *string             `json:"comment,omitempty" jsonschema:"A comment to add, in Markdown."`
		Move      string              `json:"move,omitempty" jsonschema:"A status to move it to, by name, at the end of its column; its own status changes nothing."`
		Unclaim   bool                `json:"unclaim,omitempty" jsonschema:"Give up your claim last; already done if an earlier action finished the ticket."`
	}

	bulkCriterionArgs struct {
		Criterion string         `json:"criterion" jsonschema:"The criterion, such as AC-3."`
		State     string         `json:"state" enum:"met,open" jsonschema:"met, with evidence or a note; or open, to reopen one you marked."`
		Evidence  []evidenceArgs `json:"evidence,omitempty" jsonschema:"What shows it is met: tests, commits, reviews or notes."`
		Note      string         `json:"note,omitempty" jsonschema:"A note: evidence when marking met, said in the history when reopening."`
	}

	evidenceArgs struct {
		Kind   string `json:"kind" enum:"test,commit,review,note" jsonschema:"test, commit, review or note."`
		Target string `json:"target" jsonschema:"A test as path:Name, a commit hash, a decision id, or the note's text."`
	}

	listCriteriaArgs struct {
		Ticket string `json:"ticket" jsonschema:"The ticket's key, such as VAQ-12."`
	}

	updateCriterionArgs struct {
		Ticket    string         `json:"ticket" jsonschema:"The ticket's key, such as VAQ-12."`
		Criterion string         `json:"criterion" jsonschema:"The criterion, such as AC-3 (or 3)."`
		State     string         `json:"state" enum:"met,open" jsonschema:"met, with evidence or a note; or open, to reopen one you marked."`
		Evidence  []evidenceArgs `json:"evidence,omitempty" jsonschema:"What shows it is met, up to 20: tests, commits, reviews or notes."`
		Note      string         `json:"note,omitempty" jsonschema:"A note: evidence when marking met, said in the history when reopening."`
	}

	claimArgs struct {
		LeaseMinutes int64 `json:"lease_minutes,omitempty" jsonschema:"How long to hold it, 1 to 120 minutes. Leave it out for 15."`
	}

	moveArgs struct {
		Key    string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Status string `json:"status" jsonschema:"The status to move it to, by name."`
		View   string `json:"view,omitempty" jsonschema:"summary for a short answer: key, status, category, version, assignee and claim. Leave it out for the whole ticket."`
	}

	commentArgs struct {
		Key  string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Body string `json:"body" jsonschema:"The comment, in Markdown."`
		View string `json:"view,omitempty" jsonschema:"summary for a short answer: the comment's id and the ticket's key, status, category, version, assignee and claim. Leave it out for the comment."`
	}

	linkArgs struct {
		Key  string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Kind string `json:"kind" jsonschema:"blocks, relates or duplicates: this ticket blocks, relates to or duplicates the other."`
		To   string `json:"to" jsonschema:"The other ticket's key."`
	}

	addRefArgs struct {
		Key    string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Kind   string `json:"kind" jsonschema:"requirement, design, plan, spec or other."`
		Target string `json:"target" jsonschema:"A repo path in the ticket's project's repository, such as docs/design.md (the project needs a repository set), or an http or https URL."`
		Anchor string `json:"anchor,omitempty" jsonschema:"A heading anchor in the target, such as acceptance-criteria: lower-case letters, digits and hyphens."`
		Label  string `json:"label,omitempty" jsonschema:"A name to show instead of the target, up to 120 characters."`
	}

	removeRefArgs struct {
		Key string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		ID  string `json:"id" jsonschema:"The reference's id, from the ticket's references."`
	}

	leaseArgs struct {
		Key          string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		LeaseMinutes int64  `json:"lease_minutes,omitempty" jsonschema:"How long to hold it, 1 to 120 minutes. Leave it out for 15."`
		View         string `json:"view,omitempty" jsonschema:"summary for a short answer: key, status, category, version, assignee and claim. Leave it out for the whole ticket."`
	}

	getBriefArgs struct {
		Project  string `json:"project" jsonschema:"The project's key, such as VAQ."`
		Revision int64  `json:"revision,omitempty" jsonschema:"An earlier revision to read. Leave it out for the current brief."`
	}

	saveBriefArgs struct {
		Project  string `json:"project" jsonschema:"The project's key, such as VAQ."`
		Body     string `json:"body" jsonschema:"The whole brief, in Markdown; it replaces the current text."`
		Revision int64  `json:"revision,omitempty" jsonschema:"The revision you read; the save is refused if the brief changed since. Leave it out only to write a project's first brief."`
	}

	getPlanArgs struct {
		Key      string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Revision int64  `json:"revision,omitempty" jsonschema:"An earlier revision to read. Leave it out for the current plan."`
	}

	savePlanArgs struct {
		Key      string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Body     string `json:"body" jsonschema:"The whole plan, in Markdown; it replaces the current text."`
		Revision int64  `json:"revision,omitempty" jsonschema:"The revision you read; the save is refused if the plan changed since. Leave it out only to write a ticket's first plan."`
	}

	askDecisionArgs struct {
		Project        string           `json:"project" jsonschema:"The project's key, such as VAQ."`
		Kind           string           `json:"kind" jsonschema:"question (for the owner), approval (of a plan, a merge or a release) or ruling (a call you made, recorded with its answer)."`
		Question       string           `json:"question" jsonschema:"What is to be decided, in a sentence or two."`
		Tickets        []string         `json:"tickets,omitempty" jsonschema:"The tickets it concerns, by key, all in the project. A plan approval names at least one; leave it out for a project-level decision."`
		Subject        string           `json:"subject,omitempty" jsonschema:"For an approval: plan, merge or release."`
		Options        []decisionOption `json:"options,omitempty" jsonschema:"The answers offered, each a label and its trade-off. An approval's must include Approve, the only option that approves; without options it offers Approve and Request changes."`
		Recommended    string           `json:"recommended,omitempty" jsonschema:"The label of the option you recommend; it must be one of the options."`
		Recommendation string           `json:"recommendation,omitempty" jsonschema:"Why you recommend it."`
		Why            string           `json:"why,omitempty" jsonschema:"Why the decision matters."`
		Run            string           `json:"run,omitempty" jsonschema:"The run it was made in. A merge approval needs it: Vaquero pins the run's branch head, and the approval covers all of the run's open tickets, so leave tickets out."`
		Runs           []string         `json:"runs,omitempty" jsonschema:"For a release approval: the merged runs it covers, 1 to 50."`
		Tag            string           `json:"tag,omitempty" jsonschema:"For a release approval: the version tag, such as v0.1.11."`
		Answer         string           `json:"answer,omitempty" jsonschema:"For a ruling only: the option you chose, by label, or your answer in words."`
		Note           string           `json:"note,omitempty" jsonschema:"For a ruling only: a one-line reason."`
		Basis          string           `json:"basis,omitempty" jsonschema:"assumed: a question recording what you assumed without anyone deciding, asked without options; the owner confirms or changes it, and it never waits in the owner's inbox. found: a ruling recording a decision made earlier, found in a document, ticket or commit. Leave it out otherwise."`
		Source         string           `json:"source,omitempty" jsonschema:"Where it was found (required with basis found), or where the assumption was written (optional with basis assumed); one line, at most 500 characters."`
	}

	listTrailArgs struct {
		Project string `json:"project" jsonschema:"The project's key, such as VAQ."`
		Kind    string `json:"kind,omitempty" jsonschema:"decided, called or assumed, to show one kind alone. Leave it out for all, with the brief's revisions."`
		Limit   int    `json:"limit,omitempty" jsonschema:"At most this many, the newest (500 at most and by default)."`
	}

	runArgs struct {
		Project string `json:"project" jsonschema:"The project's key, such as VAQ."`
		Name    string `json:"name" jsonschema:"The run's name, in any case."`
	}

	createRunArgs struct {
		Project string   `json:"project" jsonschema:"The project's key, such as VAQ."`
		Name    string   `json:"name" jsonschema:"The run's name: lower-case letters, digits and hyphens, at most 40. Taken in any case."`
		Branch  string   `json:"branch,omitempty" jsonschema:"The branch it is worked on; the name if left out. Two unmerged runs of a project can't share a branch."`
		Tickets []string `json:"tickets,omitempty" jsonschema:"The tickets it starts with, by key. Each moves to In progress if it is in Backlog or Todo."`
	}

	updateRunArgs struct {
		Project string   `json:"project" jsonschema:"The project's key, such as VAQ."`
		Name    string   `json:"name" jsonschema:"The run's name, in any case."`
		Add     []string `json:"add,omitempty" jsonschema:"Tickets to add, by key."`
		Remove  []string `json:"remove,omitempty" jsonschema:"Tickets to remove, by key."`
		Branch  *string  `json:"branch,omitempty" jsonschema:"A new branch, while no merge approval on the run is open."`
	}

	recordAuditArgs struct {
		Project string   `json:"project" jsonschema:"The project's key, such as VAQ."`
		Kind    string   `json:"kind" jsonschema:"qa, hygiene, continuity or docs."`
		Commit  string   `json:"commit,omitempty" jsonschema:"The commit the audit looked at: 7 to 64 hexadecimal characters."`
		Note    string   `json:"note,omitempty" jsonschema:"One line: what was covered. At most 500 characters."`
		Tickets []string `json:"tickets,omitempty" jsonschema:"The tickets the audit filed, by key, at most 100."`
	}

	listAuditsArgs struct {
		Project string `json:"project" jsonschema:"The project's key, such as VAQ."`
		Kind    string `json:"kind,omitempty" jsonschema:"qa, hygiene, continuity or docs: adds that kind's records, newest first, as history."`
		Limit   int64  `json:"limit,omitempty" jsonschema:"At most this many history records, 1 to 100. Leave it out for 20."`
	}

	decisionOption struct {
		Label    string `json:"label" jsonschema:"The option's label."`
		Tradeoff string `json:"tradeoff,omitempty" jsonschema:"What choosing it costs."`
	}

	answerDecisionArgs struct {
		ID     string `json:"id" jsonschema:"The decision's id."`
		Option string `json:"option,omitempty" jsonschema:"The owner's choice, by the option's label."`
		Text   string `json:"text,omitempty" jsonschema:"The owner's answer in words, when it is none of the options."`
		Note   string `json:"note,omitempty" jsonschema:"A note on the answer."`
		Words  string `json:"words,omitempty" jsonschema:"The owner's own words, quoted from your conversation. An agent must send them: it relays the owner's answer, never its own."`
		MoveOn *bool  `json:"move_on,omitempty" jsonschema:"Whether the owner said to move on (true: a question's ticket goes to Todo, an approval takes its step) or to hold (false: the answer is recorded and waits for go_decision). Leave it out and an answer that has a step is held; where nothing moves on, leave it out."`
	}

	goDecisionArgs struct {
		ID    string `json:"id" jsonschema:"The held decision's id."`
		Words string `json:"words,omitempty" jsonschema:"The owner's own words saying go ahead, quoted from your conversation. An agent must send them: it relays the owner's go, never its own."`
	}

	withdrawDecisionArgs struct {
		ID string `json:"id" jsonschema:"The decision's id."`
	}

	listDecisionsArgs struct {
		Project string `json:"project,omitempty" jsonschema:"Only this project's decisions, by key."`
		State   string `json:"state,omitempty" jsonschema:"open, answered or withdrawn."`
		Kind    string `json:"kind,omitempty" jsonschema:"question, ruling or approval."`
		Ticket  string `json:"ticket,omitempty" jsonschema:"Only decisions about this ticket, by key."`
		Run     string `json:"run,omitempty" jsonschema:"Only decisions naming this run, by name; needs project."`
		Limit   int64  `json:"limit,omitempty" jsonschema:"At most this many, up to 500. Leave it out for 100."`
	}

	readFileArgs struct {
		Project string `json:"project" jsonschema:"The project's key, such as VAQ."`
		Path    string `json:"path" jsonschema:"The file's path in the project's repository, such as docs/design.md."`
		At      string `json:"at,omitempty" jsonschema:"A branch, tag or commit hash to read it at. Leave it out for the main branch."`
	}

	projectArgs struct {
		Project string `json:"project" jsonschema:"The project's key, such as VAQ."`
	}

	unlinkArgs struct {
		LinkID string `json:"link_id" jsonschema:"The link's id, as get_ticket lists it."`
	}

	listSessionsArgs struct {
		All bool `json:"all,omitempty" jsonschema:"Also the sessions that ended in the last day."`
	}

	setDoingArgs struct {
		Doing string `json:"doing" jsonschema:"What your session is doing now, in at most 120 characters, such as Building VAQ-12. An empty string clears it."`
	}

	waitArgs struct {
		Decisions []string `json:"decisions,omitempty" jsonschema:"Decision ids to wait on, up to 20: the wait is done when none is open (answered, held or not, or withdrawn)."`
		Ready     string   `json:"ready,omitempty" jsonschema:"A ticket's key: the wait is done when it is ready, as ready_tickets reads it."`
		ForMe     bool     `json:"for_me,omitempty" jsonschema:"Done when a decision you asked is answered, withdrawn or resumed after since."`
		Since     int64    `json:"since,omitempty" jsonschema:"With for_me, the seq the last wait answered: only changes after it count. Leave it out for changes from now."`
	}

	logWorkArgs struct {
		Key  string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Body string `json:"body" jsonschema:"What was done, in Markdown: one to 4,000 characters. With next, what comes next."`
		Next bool   `json:"next,omitempty" jsonschema:"True to set the ticket's next line: what you will do next, kept current while you work, so where it stopped can say it if your session ends."`
	}

	whereStoppedArgs struct {
		Project string `json:"project" jsonschema:"The project's key, such as VAQ."`
	}

	listWorkLogArgs struct {
		Key   string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		Limit int64  `json:"limit,omitempty" jsonschema:"At most this many entries, newest first, up to 200. Leave it out for 50."`
	}

	unclaimArgs struct {
		Key  string `json:"key" jsonschema:"The ticket's key, such as VAQ-12."`
		View string `json:"view,omitempty" jsonschema:"summary for a short answer: key, status, category, version, assignee and claim. Leave it out for the whole ticket."`
	}
)

// toolNames is every tool, sorted.
var toolNames = []string{
	"answer_decision", "ask_decision", "bulk_update", "claim_ticket", "create_comment", "create_reference", "create_run", "create_ticket", "delete_reference", "get_brief", "get_me", "get_plan", "get_run", "get_ticket",
	"go_decision", "heartbeat", "link_tickets", "list_audits", "list_commits", "list_criteria", "list_decisions", "list_projects", "list_runs", "list_sessions", "list_statuses", "list_tags", "list_tickets", "list_trail", "list_work_log", "log_work", "move_ticket", "read_file", "ready_tickets", "recent_activity", "record_audit", "save_brief", "save_plan",
	"search", "set_doing", "unclaim_ticket", "unlink_tickets", "update_criterion", "update_run", "update_ticket", "wait", "where_stopped", "withdraw_decision",
}

// WaitSeconds is how long the wait tool holds its request: under the 60 s
// write timeout of /mcp, whose calls run in-process (ruling Y-R5). A
// variable only so tests can shorten it.
var WaitSeconds = 45

// ToolNames is every tool's name, sorted.
func ToolNames() []string { return append([]string(nil), toolNames...) }

// request is one /api/v1 call a tool makes.
type request struct {
	method, path string
	query        url.Values
	body         any
}

func get(path string, q url.Values) request {
	return request{method: http.MethodGet, path: path, query: q}
}
func post(path string, body any) request {
	return request{method: http.MethodPost, path: path, body: body}
}

func del(path string) request { return request{method: http.MethodDelete, path: path} }

// viewed is rq asking for view (?view=), when one is given.
func viewed(rq request, view string) request {
	if view != "" {
		rq.query = url.Values{"view": {view}}
	}
	return rq
}

// runPath is a project's run's API path.
func runPath(project, name string) string {
	return "/projects/" + url.PathEscape(project) + "/runs/" + url.PathEscape(name)
}

// briefPath is a project's brief's API path.
func briefPath(project string) string { return "/projects/" + url.PathEscape(project) + "/brief" }

// ticketPath is a ticket key's API path.
func ticketPath(key, rest string) string { return "/tickets/" + url.PathEscape(key) + rest }

// addTools adds every tool to s.
func addTools(s *mcp.Server, c *caller) {
	add(s, c, "list_projects", "List projects", true,
		"Every project, with its key, name and open ticket count.",
		func(noArgs) request { return get("/projects", nil) })
	add(s, c, "list_tickets", "List a project's tickets", true,
		"A project's tickets in board order, each with its key, title, status, priority, assignee, tags, whether it is ready, its claim and its version.",
		func(in listTicketsArgs) request {
			q := url.Values{}
			set(q, "status", in.Status)
			set(q, "tag", in.Tag)
			flag(q, "mine", in.Mine)
			flag(q, "open", in.Open)
			num(q, "limit", in.Limit)
			return get("/projects/"+url.PathEscape(in.Project)+"/tickets", q)
		})
	add(s, c, "get_ticket", "Get a ticket", true,
		"One ticket with its description, tags, sub-tickets, links, comments, attachments (name, type, size and url), claim, version and tier. With the project's agent workflow on it also has readiness: whether it passes the workflow's gate and the reasons it doesn't.",
		func(in keyArgs) request { return get(ticketPath(in.Key, ""), nil) })
	add(s, c, "get_brief", "Get a project's brief", true,
		"A project's brief: what it is, who it is for, its constraints and its first architectural choices, a Markdown document with every revision kept: its text, revision, who wrote it and when. Pass revision for an earlier one.",
		func(in getBriefArgs) request {
			var q url.Values
			if in.Revision > 0 {
				q = url.Values{"revision": {strconv.FormatInt(in.Revision, 10)}}
			}
			return get(briefPath(in.Project), q)
		})
	add(s, c, "get_plan", "Get a plan", true,
		"A ticket's plan, a Markdown document with every revision kept: its text, revision, who wrote it and when. Pass revision for an earlier one.",
		func(in getPlanArgs) request {
			if in.Revision > 0 {
				return get(ticketPath(in.Key, "/plan/revisions/"+strconv.FormatInt(in.Revision, 10)), nil)
			}
			return get(ticketPath(in.Key, "/plan"), nil)
		})
	add(s, c, "read_file", "Read a repository file", true,
		"A file in the project's repository, at the main branch or at a revision: its path, the revision, blob id, size and text (left out when it is too large, over 512 KiB, or isn't text). Use it to read a ticket's references.",
		func(in readFileArgs) request {
			var q url.Values
			if in.At != "" {
				q = url.Values{"at": {in.At}}
			}
			return get("/projects/"+url.PathEscape(in.Project)+"/files/"+(&url.URL{Path: in.Path}).EscapedPath(), q)
		})
	add(s, c, "list_runs", "List a project's runs", true,
		"A project's runs, unmerged first, each with its state (working, in_review, merged or released), branch, tickets and the models worked, read from git when the repo can be (git_problem says why not).",
		func(in projectArgs) request { return get("/projects/"+url.PathEscape(in.Project)+"/runs", nil) })
	add(s, c, "record_audit", "Record that an audit ran", false,
		"Record that an audit of a kind (qa, hygiene, continuity or docs) ran on a project: the commit it looked at, a one-line note and the tickets it filed. Any actor may record. It gates nothing.",
		func(in recordAuditArgs) request {
			b := map[string]any{"kind": in.Kind}
			if in.Commit != "" {
				b["commit"] = in.Commit
			}
			if in.Note != "" {
				b["note"] = in.Note
			}
			if in.Tickets != nil {
				b["tickets"] = in.Tickets
			}
			return post("/projects/"+url.PathEscape(in.Project)+"/audits", b)
		})
	add(s, c, "list_audits", "List a project's audits", true,
		"The four kinds of audit (qa, hygiene, continuity, docs) in order, each with its last record (null if it never ran), days_since and runs_merged_since. Whether one is due comes from the project's workflow settings, not from here. With kind, also that kind's records, newest first.",
		func(in listAuditsArgs) request {
			q := url.Values{}
			if in.Kind != "" {
				q.Set("kind", in.Kind)
			}
			num(q, "limit", in.Limit)
			return get("/projects/"+url.PathEscape(in.Project)+"/audits", q)
		})
	add(s, c, "get_run", "Get a run", true,
		"One run with its state, tickets, pinned head, a note on an approved commit not in main yet, and the ids of its decisions.",
		func(in runArgs) request { return get(runPath(in.Project, in.Name), nil) })
	add(s, c, "create_run", "Make a run", false,
		"Make a run: a named set of a project's tickets worked on one branch and merged together. Its tickets move to In progress. Vaquero never merges, tags or pushes; it reads git.",
		func(in createRunArgs) request {
			b := map[string]any{"name": in.Name}
			if in.Branch != "" {
				b["branch"] = in.Branch
			}
			if in.Tickets != nil {
				b["tickets"] = in.Tickets
			}
			return post("/projects/"+url.PathEscape(in.Project)+"/runs", b)
		})
	add(s, c, "update_run", "Change a run", false,
		"Add tickets to a run, remove them, or change its branch. Refused once the run is merged, while a merge approval on it is open, and while an Approve on it waits for the merge with the approved commit still on its branch or in main. There is no tool to remove a run.",
		func(in updateRunArgs) request {
			b := map[string]any{}
			if in.Add != nil {
				b["add"] = in.Add
			}
			if in.Remove != nil {
				b["remove"] = in.Remove
			}
			if in.Branch != nil {
				b["branch"] = *in.Branch
			}
			return request{method: http.MethodPatch, path: runPath(in.Project, in.Name), body: b}
		})
	add(s, c, "list_tags", "List a project's tags", true,
		"A project's tags, each with the number of tickets that carry it.",
		func(in projectArgs) request { return get("/projects/"+url.PathEscape(in.Project)+"/tags", nil) })
	add(s, c, "list_statuses", "List a project's statuses", true,
		"A project's statuses in order, each with its category and the number of tickets in it.",
		func(in projectArgs) request { return get("/projects/"+url.PathEscape(in.Project)+"/statuses", nil) })
	add(s, c, "get_me", "Who am I", true,
		"The actor the server sees you as: your name, kind and, for an agent, how it was named.",
		func(noArgs) request { return get("/me", nil) })
	add(s, c, "list_sessions", "List agent sessions", true,
		"The live agent sessions, oldest first: each one's name, agent, harness, model, worktree, branch, project, what it waits on, what it is doing, the tickets claimed in it, shared_with, the other live sessions in its worktree or on its branch, and current, true on your own session. If shared_with names any on the session marked current, stop and ask the owner in the terminal whether to continue before you claim, edit files or branch. Pass all for those that ended in the last day too.",
		func(in listSessionsArgs) request {
			q := url.Values{}
			flag(q, "all", in.All)
			return get("/sessions", q)
		})
	add(s, c, "list_work_log", "List a ticket's work log", true,
		"A ticket's work log entries, newest first: each one's author, text and time. Read it to resume work.",
		func(in listWorkLogArgs) request {
			q := url.Values{}
			num(q, "limit", in.Limit)
			return get(ticketPath(in.Key, "/work-log"), q)
		})
	add(s, c, "list_commits", "List a ticket's commits", true,
		"The commits on the project's main branch that mention a ticket's key, newest first, with their diffstat and the release that first holds the newest. Needs the project's repository.",
		func(in keyArgs) request { return get(ticketPath(in.Key, "/commits"), nil) })
	add(s, c, "list_criteria", "List a ticket's acceptance criteria", true,
		"A ticket's acceptance criteria, each with its number (AC-3), words, state (open, met or waived) and evidence checked against main. Mark one with update_criterion.",
		func(in listCriteriaArgs) request { return get(ticketPath(in.Ticket, "/criteria"), nil) })
	add(s, c, "list_trail", "List a project's trail", true,
		"A project's trail, oldest first: each decision a person made (decided; basis found when it was found in a document, ticket or commit, with its source), each call an agent made (called), each assumption not yet confirmed or changed (assumed), and the brief's revisions. Pass kind for one kind alone.",
		func(in listTrailArgs) request {
			q := url.Values{}
			if in.Kind != "" {
				q.Set("kind", in.Kind)
			}
			if in.Limit > 0 {
				q.Set("limit", strconv.Itoa(in.Limit))
			}
			return get("/projects/"+url.PathEscape(in.Project)+"/trail", q)
		})
	add(s, c, "where_stopped", "Where a project stopped", true,
		"Where a project's work stopped, read from stored facts, so it is right after a session ended mid-task: the in-progress tickets with each one's last work log entry and next line, the next three ready tickets, the open questions (assumptions counted apart), and the unmerged runs with their commits past main when the server has the repository, else the last head Vaquero recorded. idle says nothing happened for three days. Read it before resuming a project.",
		func(in whereStoppedArgs) request {
			return get("/projects/"+url.PathEscape(in.Project)+"/stopped", nil)
		})
	add(s, c, "list_decisions", "List decisions", true,
		"Questions, rulings and approvals, newest first, each with its options, state, answer (direct from the owner or relayed), and for an approved plan the approvals it pinned. An approval answered Approve with held true isn't a go yet: wait until held is false (the owner's Go).",
		func(in listDecisionsArgs) request {
			q := url.Values{}
			set(q, "project", in.Project)
			set(q, "state", in.State)
			set(q, "kind", in.Kind)
			set(q, "ticket", in.Ticket)
			set(q, "run", in.Run)
			num(q, "limit", in.Limit)
			return get("/decisions", q)
		})
	add(s, c, "ready_tickets", "List ready tickets", true,
		"Tickets ready to be worked on: in a todo status, unassigned, unclaimed, not blocked and with no open sub-tickets. Most urgent first. In a project with the agent workflow on, only tickets with a current plan approval, each with its tier and readiness. With work plan, the tickets to plan instead (an unplanned or stale plan, an epic once), oldest change first.",
		func(in readyArgs) request {
			q := url.Values{}
			set(q, "project", in.Project)
			num(q, "limit", in.Limit)
			set(q, "work", in.Work)
			return get("/ready", q)
		})
	add(s, c, "search", "Search", true,
		"Find tickets by words in their titles, descriptions and comments: at most 50, best first.",
		func(in searchArgs) request { return get("/search", url.Values{"q": {in.Query}}) })
	add(s, c, "recent_activity", "Recent activity", true,
		"Changes across every project, oldest first, each with a seq: pass after to see only newer ones, or newest for the latest few. Filter by project, who, kind, ticket, from and to. A page holds at most 100: to read further back, call again with before set to the lowest seq you got, until an answer is empty.",
		func(in activityArgs) request {
			q := url.Values{}
			num(q, "after", in.After)
			num(q, "newest", in.Newest)
			num(q, "before", in.Before)
			for k, v := range map[string]string{"project": in.Project, "who": in.Who, "ticket": in.Ticket, "from": in.From, "to": in.To} {
				if v != "" {
					q.Set(k, v)
				}
			}
			for _, k := range in.Kind {
				q.Add("kind", k)
			}
			return get("/events", q)
		})
	add(s, c, "create_ticket", "Create a ticket", false,
		"Create a ticket in a project. Only the title is required.",
		func(in createArgs) request {
			b := map[string]any{"title": in.Title}
			for k, v := range map[string]string{"body": in.Body, "status": in.Status, "assignee": in.Assignee, "milestone": in.Milestone, "parent": in.Parent, "tier": in.Tier, "model": in.Model} {
				if v != "" {
					b[k] = v
				}
			}
			if in.Priority != 0 {
				b["priority"] = in.Priority
			}
			if in.Tags != nil {
				b["tags"] = in.Tags
			}
			return post("/projects/"+url.PathEscape(in.Project)+"/tickets", b)
		})
	add(s, c, "update_ticket", "Update a ticket", false,
		"Change only the fields given. Pass the version you read to have the change refused if someone else changed the ticket since.",
		func(in updateArgs) request {
			b := in.body()
			if in.Version != 0 {
				b["version"] = in.Version
			}
			return viewed(request{method: http.MethodPatch, path: ticketPath(in.Key, ""), body: b}, in.View)
		})
	addWithSchema(s, c, "bulk_update", "Update tickets in bulk", false,
		"Work several tickets in one call, up to 100. Each item names a ticket and any of project, claim, heartbeat, update, criteria, comment, move and unclaim, which run in that order; "+
			"the first that fails skips the rest of that item, and a stale version runs none of it. Answers one short result per item, in order: key, ok, status, version, and error and skipped when it failed.",
		schemaOf[bulkArgs](),
		func(in bulkArgs) request {
			items := make([]map[string]any, len(in.Items))
			for i, it := range in.Items {
				b := map[string]any{"key": it.Key}
				if it.Version != 0 {
					b["version"] = it.Version
				}
				if it.Project != "" {
					b["project"] = it.Project
				}
				for k, l := range map[string]*claimArgs{"claim": it.Claim, "heartbeat": it.Heartbeat} {
					if l != nil {
						b[k] = map[string]int64{}
						if l.LeaseMinutes != 0 {
							b[k] = map[string]int64{"lease_minutes": l.LeaseMinutes}
						}
					}
				}
				if it.Update != nil {
					b["update"] = it.Update.body()
				}
				if len(it.Criteria) > 0 {
					cs := make([]map[string]any, len(it.Criteria))
					for j, c := range it.Criteria {
						cs[j] = criterionBody(c.State, c.Evidence, c.Note)
						cs[j]["criterion"] = c.Criterion
					}
					b["criteria"] = cs
				}
				if it.Comment != nil {
					b["comment"] = *it.Comment
				}
				if it.Move != "" {
					b["move"] = it.Move
				}
				if it.Unclaim {
					b["unclaim"] = true
				}
				items[i] = b
			}
			return post("/tickets/bulk", map[string]any{"items": items})
		})
	addWithSchema(s, c, "update_criterion", "Mark an acceptance criterion", false,
		"Mark one of a ticket's acceptance criteria (AC-3 in its description) met, with evidence: a test as path:Name, a commit, a review (a decision id) or a note; "+
			"or reopen one you marked. Waiving is the owner's. Answers with the criterion, each piece of evidence checked against main (unchecked evidence still counts). "+
			"Before moving a ticket to review, mark each criterion met, or say in the work log why one is still open.",
		schemaOf[updateCriterionArgs](),
		func(in updateCriterionArgs) request {
			return post(ticketPath(in.Ticket, "/criteria/"+url.PathEscape(in.Criterion)), criterionBody(in.State, in.Evidence, in.Note))
		})
	add(s, c, "move_ticket", "Move a ticket", false,
		"Move a ticket to another status, at the end of its column. Moving it to review or done with acceptance criteria open answers with a warning.",
		func(in moveArgs) request {
			return viewed(post(ticketPath(in.Key, "/move"), map[string]string{"status": in.Status}), in.View)
		})
	add(s, c, "create_comment", "Add a comment", false,
		"Add a comment to a ticket, in Markdown.",
		func(in commentArgs) request {
			return viewed(post(ticketPath(in.Key, "/comments"), map[string]string{"body": in.Body}), in.View)
		})
	add(s, c, "log_work", "Log work on a ticket", false,
		"Append an entry to a ticket's work log: what you did, in Markdown, up to 4,000 characters. With next true, the entry is the ticket's next line instead: what you will do next. Keep it current while you work (the newest one counts), so where it stopped can say it if your session ends. Entries can't be edited or deleted. Use comments for questions to the owner; use the log for progress.",
		func(in logWorkArgs) request {
			b := map[string]any{"body": in.Body}
			if in.Next {
				b["next"] = true
			}
			return post(ticketPath(in.Key, "/work-log"), b)
		})
	add(s, c, "save_brief", "Save a project's brief", false,
		"Write a project's brief, or revise it: send the whole text and the revision you read. If someone saved since, nothing is written and the error says so; read it again with get_brief.",
		func(in saveBriefArgs) request {
			b := map[string]any{"body": in.Body}
			if in.Revision != 0 {
				b["revision"] = in.Revision
			}
			return request{method: http.MethodPut, path: briefPath(in.Project), body: b}
		})
	add(s, c, "save_plan", "Save a plan", false,
		"Write a ticket's plan, or revise it: send the whole text and the revision you read. If someone saved since, nothing is written and the error says so; read it again with get_plan.",
		func(in savePlanArgs) request {
			b := map[string]any{"body": in.Body}
			if in.Revision != 0 {
				b["revision"] = in.Revision
			}
			return request{method: http.MethodPut, path: ticketPath(in.Key, "/plan"), body: b}
		})
	add(s, c, "ask_decision", "Ask for a decision", false,
		"Park a question for the owner, ask for an approval, or record a ruling you made (kind ruling, with answer and note), open to the owner's overruling. Never answer your own question: relay the owner's answer with answer_decision. An approval answered Approve with held true isn't a go yet: wait until held is false (the owner's Go) before acting.",
		func(in askDecisionArgs) request {
			b := map[string]any{"project": in.Project, "kind": in.Kind, "question": in.Question}
			for k, v := range map[string]string{"subject": in.Subject, "recommended": in.Recommended, "recommendation": in.Recommendation, "why": in.Why, "run": in.Run,
				"basis": in.Basis, "source": in.Source} {
				if v != "" {
					b[k] = v
				}
			}
			if in.Tickets != nil {
				b["tickets"] = in.Tickets
			}
			if in.Runs != nil {
				b["runs"] = in.Runs
			}
			if in.Tag != "" {
				b["tag"] = in.Tag
			}
			if in.Options != nil {
				b["options"] = in.Options
			}
			if in.Answer != "" || in.Note != "" {
				a := map[string]string{"text": in.Answer}
				for _, o := range in.Options {
					if strings.EqualFold(strings.TrimSpace(o.Label), strings.TrimSpace(in.Answer)) {
						a = map[string]string{"option": o.Label}
					}
				}
				if in.Note != "" {
					a["note"] = in.Note
				}
				b["answer"] = a
			}
			return post("/decisions", b)
		})
	add(s, c, "answer_decision", "Relay the owner's answer", false,
		"Record the answer the owner gave you in conversation to an open question or approval, or the owner's overruling of a ruling, quoting the owner's words. Only the owner decides; the answer is stored as relayed by you, the agent vaquero mcp --agent names, and is refused without one.",
		func(in answerDecisionArgs) request {
			b := map[string]any{}
			for k, v := range map[string]string{"option": in.Option, "text": in.Text, "note": in.Note, "words": in.Words} {
				if v != "" {
					b[k] = v
				}
			}
			if in.MoveOn != nil {
				b["move_on"] = *in.MoveOn
			}
			return post("/decisions/"+url.PathEscape(in.ID)+"/answer", b)
		})
	add(s, c, "go_decision", "Relay the owner's go", false,
		"Resume an answer that is on hold, when the owner tells you to go ahead, quoting the owner's words: a question's tickets move to Todo, an approval's step is released. Recorded as relayed by you, the agent vaquero mcp --agent names; refused without the owner's words. Never go on your own.",
		func(in goDecisionArgs) request {
			b := map[string]string{}
			if in.Words != "" {
				b["words"] = in.Words
			}
			return post("/decisions/"+url.PathEscape(in.ID)+"/go", b)
		})
	add(s, c, "withdraw_decision", "Withdraw a decision", false,
		"Withdraw an open decision, as the agent vaquero mcp --agent names. Only who asked it, or the owner, can withdraw it; never withdraw one someone else asked.",
		func(in withdrawDecisionArgs) request {
			return post("/decisions/"+url.PathEscape(in.ID)+"/withdraw", map[string]string{})
		})
	add(s, c, "wait", "Wait for the owner", true,
		"Wait until the owner answers: every decision in decisions is no longer open, the ready ticket is ready, and with for_me a decision you asked changed. Give at least one. It holds up to 45 seconds; "+
			"when done is false, the note says to call wait again (with for_me, pass since, the seq it answered). Each decision comes back with its answer; held true means approved but on hold until the owner's Go, so stop and report it; withdrawn means it was taken back.",
		func(in waitArgs) request {
			q := url.Values{"timeout": {strconv.Itoa(WaitSeconds)}}
			for _, id := range in.Decisions {
				q.Add("decision", id)
			}
			set(q, "ready", in.Ready)
			flag(q, "for_me", in.ForMe)
			if in.ForMe && in.Since > 0 {
				q.Set("since", strconv.FormatInt(in.Since, 10))
			}
			return get("/wait", q)
		})
	add(s, c, "link_tickets", "Link two tickets", false,
		"Record that one ticket blocks, relates to or duplicates another. A blocking loop is refused.",
		func(in linkArgs) request {
			return post(ticketPath(in.Key, "/links"), map[string]string{"kind": in.Kind, "to": in.To})
		})
	add(s, c, "unlink_tickets", "Remove a link between tickets", false,
		"Remove a link by its id, which get_ticket lists on each of its links. Answers {\"ok\": true}.",
		func(in unlinkArgs) request { return del("/links/" + url.PathEscape(in.LinkID)) })
	add(s, c, "create_reference", "Add a reference to a ticket", false,
		"Point a ticket at the document that governs it: a repo path (in the project's repository; it needn't be on main yet) or an http or https URL, as a requirement, design, plan, spec or other. Answers with the reference and its id.",
		func(in addRefArgs) request {
			b := map[string]string{"kind": in.Kind, "target": in.Target}
			set1(b, "anchor", in.Anchor)
			set1(b, "label", in.Label)
			return post(ticketPath(in.Key, "/refs"), b)
		})
	add(s, c, "delete_reference", "Remove a reference from a ticket", false,
		"Remove one of a ticket's references, by its id. Answers {\"ok\": true}.",
		func(in removeRefArgs) request { return del(ticketPath(in.Key, "/refs/"+url.PathEscape(in.ID))) })
	add(s, c, "claim_ticket", "Claim a ticket", false,
		"Claim a ticket to work on it: it is assigned to you and moved to in progress, and no one else can claim it until your lease ends. Claiming your own claim renews it.",
		func(in leaseArgs) request {
			return viewed(post(ticketPath(in.Key, "/claim"), leaseBody(in.LeaseMinutes)), in.View)
		})
	add(s, c, "heartbeat", "Renew a claim", false,
		"Extend your claim on a ticket from now, so it doesn't lapse while you work.",
		func(in leaseArgs) request {
			return viewed(post(ticketPath(in.Key, "/heartbeat"), leaseBody(in.LeaseMinutes)), in.View)
		})
	add(s, c, "set_doing", "Say what you are doing", false,
		"Say what your session is doing, shown with it to the owner and other agents. Only through vaquero mcp, whose session it is; outside one it is refused.",
		func(in setDoingArgs) request {
			return post("/sessions/current/touch", map[string]string{"doing": in.Doing})
		})
	add(s, c, "unclaim_ticket", "Unclaim a ticket", false,
		"Give up your claim on a ticket, leaving its status and assignee as they are.",
		func(in unclaimArgs) request { return viewed(post(ticketPath(in.Key, "/unclaim"), nil), in.View) })
}

// body is the fields as the API's ticket request names them; only those
// given are sent.
func (f fieldArgs) body() map[string]any {
	b := map[string]any{}
	for k, v := range map[string]*string{"title": f.Title, "body": f.Body, "status": f.Status, "assignee": f.Assignee, "milestone": f.Milestone, "parent": f.Parent, "tier": f.Tier, "model": f.Model} {
		if v != nil {
			b[k] = *v
		}
	}
	if f.Priority != nil {
		b["priority"] = *f.Priority
	}
	for k, v := range map[string][]string{"tags": f.Tags, "add_tags": f.AddTags, "remove_tags": f.RemoveTags} {
		if v != nil {
			b[k] = v
		}
	}
	return b
}

func set(q url.Values, k, v string) {
	if v != "" {
		q.Set(k, v)
	}
}

// set1 sets k in a JSON body when v is given.
func set1(b map[string]string, k, v string) {
	if v != "" {
		b[k] = v
	}
}

func flag(q url.Values, k string, v bool) {
	if v {
		q.Set(k, "1")
	}
}

func num(q url.Values, k string, v int64) {
	if v != 0 {
		q.Set(k, strconv.FormatInt(v, 10))
	}
}

func leaseBody(minutes int64) any {
	if minutes == 0 {
		return nil
	}
	return map[string]int64{"lease_minutes": minutes}
}

// annotations describe a tool: a read-only one changes nothing; none reach
// outside this Vaquero.
func annotations(title string, readOnly bool) *mcp.ToolAnnotations {
	closed := false
	a := &mcp.ToolAnnotations{Title: title, ReadOnlyHint: readOnly, OpenWorldHint: &closed}
	if readOnly {
		a.IdempotentHint = true
	} else {
		notDestructive := false
		a.DestructiveHint = &notDestructive
	}
	return a
}

// criterionBody is a criterion change's API body.
func criterionBody(state string, evidence []evidenceArgs, note string) map[string]any {
	b := map[string]any{"state": state}
	if len(evidence) > 0 {
		b["evidence"] = evidence
	}
	if note != "" {
		b["note"] = note
	}
	return b
}

// add adds a tool that makes the request build gives, as the caller.
func add[In any](s *mcp.Server, c *caller, name, title string, readOnly bool, desc string, build func(In) request) {
	addWithSchema(s, c, name, title, readOnly, desc, nil, build)
}

// addWithSchema is add with an input schema written out (nil infers it
// from In).
func addWithSchema[In any](s *mcp.Server, c *caller, name, title string, readOnly bool, desc string, schema json.RawMessage, build func(In) request) {
	tool := &mcp.Tool{Name: name, Title: title, Description: desc, Annotations: annotations(title, readOnly)}
	if schema != nil {
		tool.InputSchema = schema
	}
	mcp.AddTool(s, tool,
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (res *mcp.CallToolResult, out any, err error) {
			defer recoverTool(ctx, c.logger, name, &res, &err)
			body, f := c.do(ctx, build(in))
			if f != nil {
				noteCode(ctx, f.Code)
				return nil, nil, f
			}
			// A delete answers with no body: say it went through.
			if len(bytes.TrimSpace(body)) == 0 {
				body = []byte(`{"ok": true}`)
			}
			if !json.Valid(body) {
				c.logger.ErrorContext(ctx, "mcp tool answer not json", "tool", name)
				return nil, nil, errSomething
			}
			// The structured content is set here, not returned as out: the
			// SDK would add a second text copy of a list.
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: string(body)}},
				StructuredContent: structured(body),
			}, nil, nil
		})
}

// structured is a tool's REST answer as MCP structured content, which must
// be a JSON object: a list answer is wrapped as {"items": [...]}. The text
// content stays the REST answer exactly.
func structured(body []byte) json.RawMessage {
	b := bytes.TrimSpace(body)
	if len(b) > 0 && b[0] == '[' {
		return json.RawMessage(append(append([]byte(`{"items":`), b...), '}'))
	}
	return json.RawMessage(b)
}

// toolError is a refusal from the API, as the tool's error: its text is
// the API's message.
type toolError struct{ Code, Message string }

func (e *toolError) Error() string { return e.Message }

// errSomething is the answer to a failure whose cause stays in the log.
var errSomething = &toolError{Code: "server_error", Message: "Something went wrong."}

// caller makes a tool's API request in-process, as actor.
type caller struct {
	api    http.Handler
	actor  gen.Actor
	origin core.Origin // the /mcp request's, for every event a tool writes
	logger *slog.Logger
}

// do serves rq through the API and returns the answer's body, or the
// refusal.
func (c *caller) do(ctx context.Context, rq request) ([]byte, *toolError) {
	var body bytes.Buffer
	if rq.body != nil {
		if err := json.NewEncoder(&body).Encode(rq.body); err != nil {
			return nil, errSomething
		}
	}
	target := "/api/v1" + rq.path
	if len(rq.query) > 0 {
		target += "?" + rq.query.Encode()
	}
	// A fresh routing context: the /mcp request's would make the API's
	// router treat this call as a sub-route of /mcp.
	ctx = context.WithValue(middleware.WithAPIActor(core.WithOrigin(ctx, c.origin), c.actor), chi.RouteCtxKey, nil)
	req, err := http.NewRequestWithContext(ctx, rq.method, target, &body)
	if err != nil {
		return nil, &toolError{Code: "bad_request", Message: fmt.Sprintf("%s isn't a valid request.", rq.path)}
	}
	if rq.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	c.api.ServeHTTP(rec, req)
	if rec.status >= 200 && rec.status < 300 {
		return rec.body.Bytes(), nil
	}
	var fail struct {
		Error struct {
			toolError
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	if json.Unmarshal(rec.body.Bytes(), &fail) != nil || fail.Error.Message == "" {
		c.logger.ErrorContext(ctx, "mcp api answer", "status", rec.status, "path", rq.path)
		return nil, errSomething
	}
	return nil, withFields(fail.Error.toolError, fail.Error.Fields)
}

// withFields is e with the API's field messages added to its text, one per
// line, when the message doesn't already say them (a refusal over several
// names says only that some don't match).
func withFields(e toolError, fields map[string]string) *toolError {
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		if m := fields[k]; m != "" && !strings.Contains(e.Message, m) {
			e.Message += "\n" + m
		}
	}
	return &e
}

// recorder keeps an in-process answer.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (r *recorder) Header() http.Header { return r.header }
func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.body.Write(b)
}
func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.status, r.wrote = code, true
	}
}

// recoverTool turns a panic in a tool into the plain tool error, logged.
func recoverTool(ctx context.Context, logger *slog.Logger, name string, res **mcp.CallToolResult, err *error) {
	v := recover()
	if v == nil {
		return
	}
	logger.ErrorContext(ctx, "mcp tool panic", "tool", name, "err", v, "stack", string(debug.Stack()))
	noteCode(ctx, errSomething.Code)
	*res, *err = nil, errSomething
}
