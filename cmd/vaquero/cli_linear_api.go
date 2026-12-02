package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/client"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// vaquero import linear --team KEY [--project KEY] [--dry-run]
// [--key-file PATH] reads one team's issues from Linear's GraphQL API and
// makes them tickets, as the CSV form does (cli_linear.go: keys and numbers
// kept, the owner only, a new project unless --project names an empty one,
// every issue checked before anything is written), and carries what the
// CSV can't: comments, sub-issues, relations, the assignee's name, and
// each issue's address and attachments as references.
//
// What it relies on is what Linear documents, and nothing else (ruling
// N-R4):
//
//   - https://linear.app/developers/graphql: the endpoint,
//     https://api.linear.app/graphql; a personal API key is sent as
//     "Authorization: <API_KEY>", with no "Bearer" (that is for OAuth
//     tokens); errors come in an "errors" array, each with a "message" and
//     "extensions", even with HTTP 200, so any error fails the read.
//   - https://linear.app/developers/pagination: Relay-style pages, "first"
//     and "after" with pageInfo's hasNextPage and endCursor, "nodes" in
//     place of edges; 50 a page unless asked.
//   - https://linear.app/developers/rate-limiting: a request over a limit
//     is HTTP 429 with the RATELIMITED code in "errors", and Retry-After
//     in seconds.
//   - Linear's schema, https://github.com/linear/linear/blob/master/packages/sdk/src/schema.graphql:
//     teams(filter: {key: {eq}}) finds a team by key; team(id) takes its
//     id; Team.issues takes first (1 to 250), after and includeArchived;
//     issue(id) takes an issue's id. An Issue has id, identifier (ENG-123),
//     number, title, description (Markdown, or null), priority (0 none,
//     1 urgent, 2 high, 3 medium, 4 low: Vaquero's scale), url,
//     archivedAt (null while active), state {name, type}, parent
//     {identifier} (null when top-level or out of reach), assignee {name}
//     (null when unassigned), and the connections labels {name}, comments
//     {body, createdAt, user, botActor, externalUser}, relations {type,
//     relatedIssue {identifier}} and attachments {title, url}. A
//     WorkflowState's type is one of triage, backlog, unstarted, started,
//     completed, canceled, duplicate. relations are those whose source is
//     the issue (inverseRelations, not read, are the other end, so each
//     pair is read once); their type is blocks (the issue blocks
//     relatedIssue), duplicate (the issue duplicates relatedIssue, the
//     original), related, or the deprecated similar. A comment's user is
//     null when none is recorded; botActor names an app, externalUser
//     someone writing through an integration.
//
// Linear documents no answer for a refused key, so HTTP 401 and 403 are
// read as HTTP means them. Archived issues are read (includeArchived) only
// to be counted as not carried. A connection's later pages are read through
// issue(id), so nothing is cut off at a page's end.
//
// The key comes from LINEAR_API_KEY, or --key-file PATH (a regular file,
// never a symbolic link, read and trimmed). It goes only into the
// Authorization header of requests to linearEndpoint, over https, with
// redirects refused so the header never follows one; it is never stored,
// printed or logged, and no message carries it (linearClean takes it out of
// anything Linear says). This command is the only one that talks to Linear,
// and only when given a key.
//
// What it makes, through the API as the CSV form does: statuses by the
// state's type (triage and backlog in backlog, unstarted todo, started in
// progress, completed done, canceled and duplicate cancelled; a name the
// project has is that status); tickets with title, description (ending
// "Assigned in Linear to NAME." when assigned), priority and labels as
// tags; comments in the order written, each opening with its author and
// date in Linear; sub-issues as sub-tickets once every ticket exists;
// relations as links (blocks, duplicates, relates); and each issue's
// address and attachments as references of kind other. Files are never
// downloaded: an upload stays a link to Linear. A parent or relation
// outside the import, a similar relation, an address that isn't http or
// https, and a link or reference the server refuses are listed as not
// carried. A real import saves a snapshot (POST /api/v1/backups/snapshot,
// kind preimport) before its first write; without one it writes nothing.
// --dry-run reads Linear and the project (GETs only), writes nothing, takes
// no snapshot, and says what would be made.

// linearEndpoint is Linear's GraphQL endpoint; only tests change it.
var linearEndpoint = "https://api.linear.app/graphql"

// linearTransport carries the requests to Linear; nil is Go's default.
// Only tests set it (to trust a test server's certificate).
var linearTransport http.RoundTripper

// Page sizes: an issue page's nested connections count towards Linear's
// per-query complexity limit (10,000 points), so the issue pages are small
// and a connection's later pages come one issue at a time.
const (
	linearIssuePage  = 25
	linearNestedPage = 25
	linearMorePage   = 100
	linearMaxPages   = 100000 // a cursor that never ends stops here
)

// linearStateCategories are Vaquero's categories by Linear's state type.
var linearStateCategories = map[string]string{
	"triage": "backlog", "backlog": "backlog", "unstarted": "todo", "started": "in_progress",
	"completed": "done", "canceled": "cancelled", "duplicate": "cancelled",
}

// linearLinkKinds are Vaquero's link kinds by Linear's relation type, and
// the words for one in a sentence.
var (
	linearLinkKinds = map[string]string{"blocks": "blocks", "duplicate": "duplicates", "related": "relates"}
	linearRelWords  = map[string]string{"blocks": "blocks", "duplicate": "duplicates", "related": "relates to", "similar": "is similar to"}
)

// linearNotRead is what the import doesn't read from Linear.
var linearNotRead = []string{"estimates", "cycles", "projects", "milestones", "due dates", "creators", "subscribers", "reactions", "history"}

// linearExtra is what an issue from the API carries beyond a CSV row.
type linearExtra struct {
	id        string
	ident     string   // its identifier, as checked: KEY-N
	parent    string   // the parent's identifier, "" when top-level
	comments  []string // the comments as they will be posted, oldest first
	relations []linearRelation
	refs      []linearRef
}

type linearRelation struct{ kind, to string } // Linear's type, the related identifier

type linearRef struct{ target, label string }

// linearLink is a link to make between two imported issues, by number.
type linearLink struct {
	from, to int64
	kind     string // Vaquero's
}

// linearAPIResult is what an API import did, or would do, as --json
// prints it.
type linearAPIResult struct {
	DryRun     bool            `json:"dry_run"`
	Team       string          `json:"team"`
	Snapshot   string          `json:"snapshot,omitempty"`
	Projects   []linearProject `json:"projects"`
	ByStatus   []linearCount   `json:"by_status"`
	Comments   int             `json:"comments"`
	Links      int             `json:"links"`
	SubTickets int             `json:"sub_tickets"`
	References int             `json:"references"`
	Archived   int             `json:"archived"`
	NotCarried []string        `json:"not_carried"`
	NotRead    []string        `json:"not_read"`
}

// linearCount is how many tickets a status gets.
type linearCount struct {
	Status   string `json:"status"`
	Category string `json:"category"`
	Tickets  int    `json:"tickets"`
}

// linearPlan is a read team, checked: its issues in number order, and what
// to make beyond the tickets.
type linearPlan struct {
	team       string // the key, upper case
	name       string
	issues     []linearIssue
	parents    [][2]int64 // child, parent numbers
	links      []linearLink
	refs       int
	comments   int
	archived   int
	notCarried []string
}

// importLinearAPI runs the API form: the key, then Linear, then the
// server.
func (c *cmd) importLinearAPI(ctx context.Context, fl linearFlags) int {
	team := strings.ToUpper(strings.TrimSpace(*fl.team))
	if team == "" || strings.ContainsFunc(team, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }) {
		return c.finish(usageError{usage: linearUsage, hint: "--team takes a Linear team's key, such as ENG"})
	}
	key, err := linearKey(*fl.keyFile, c.set("key-file"))
	if err != nil {
		return c.finish(err)
	}
	lc := &linearClient{key: key, endpoint: linearEndpoint, hc: &http.Client{
		Transport: linearTransport,
		Timeout:   2 * time.Minute,
		// The Authorization header must never follow a redirect.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	plan, err := lc.readTeam(ctx, team)
	if err != nil {
		return c.finish(notImported{err})
	}
	targets, err := linearTargets(linearFile{issues: plan.issues}, "", strings.ToUpper(strings.TrimSpace(*fl.project)), c.set("project"))
	if err != nil {
		return c.finish(err)
	}
	lp := &targets[0]
	return c.connected(ctx, nil, func() error {
		if err := c.checkLinearTarget(ctx, lp); err != nil {
			return notImported{err}
		}
		res := linearAPIResult{DryRun: *fl.dryRun, Team: plan.team, Comments: plan.comments, References: plan.refs,
			Archived: plan.archived, NotCarried: append([]string{}, plan.notCarried...), NotRead: linearNotRead}
		if res.DryRun {
			have := lp.statuses
			if lp.Created {
				for _, s := range core.DefaultStatuses() {
					have = append(have, api.Status{Name: s[0], Category: s[1]})
				}
			}
			names, news := linearStatuses(have, plan.issues)
			lp.Tickets, lp.NewStatuses = len(plan.issues), append([]api.Status{}, news...)
			res.ByStatus = linearByStatus(append(have, news...), names, plan.issues)
			res.Links, res.SubTickets = len(plan.links), len(plan.parents)
			res.Projects = []linearProject{*lp}
			c.emit(res, func() { printLinearAPI(c.stdout, res) })
			return nil
		}
		// No snapshot, no write.
		var snap api.Snapshot
		if err := c.call(ctx, "POST", "/api/v1/backups/snapshot", map[string]string{"kind": "preimport"}, &snap); err != nil {
			return notImported{fmt.Errorf("couldn't save a snapshot before the import: %w", err)}
		}
		res.Snapshot = snap.Name
		stopped := func(err error) error {
			msg := strings.TrimSuffix(linearStopped([]linearProject{*lp}, err).Error(), ".")
			return errors.New(msg + ". The snapshot from before it is " + snap.Name + ".")
		}
		if err := c.fillLinear(ctx, lp); err != nil {
			return stopped(err)
		}
		if err := c.fillLinearExtras(ctx, lp, plan, &res); err != nil {
			return stopped(err)
		}
		names, _ := linearStatuses(lp.statuses, plan.issues)
		res.ByStatus = linearByStatus(append(lp.statuses, lp.NewStatuses...), names, plan.issues)
		res.Projects = []linearProject{*lp}
		c.emit(res, func() { printLinearAPI(c.stdout, res) })
		return nil
	})
}

// linearByStatus counts the issues by the status each becomes, in the
// order of statuses.
func linearByStatus(statuses []api.Status, names map[string]string, issues []linearIssue) []linearCount {
	n := map[string]int{}
	for _, is := range issues {
		n[strings.ToLower(names[strings.ToLower(is.status)])]++
	}
	out := []linearCount{}
	for _, s := range statuses {
		k := strings.ToLower(s.Name)
		if n[k] > 0 {
			out = append(out, linearCount{Status: s.Name, Category: s.Category, Tickets: n[k]})
			n[k] = 0
		}
	}
	return out
}

// fillLinearExtras adds, once every ticket exists, the comments and
// references (ticket by ticket, in number order), then the parents, then
// the links. A link, reference or parent the server refuses as invalid is
// listed as not carried; any other failure stops the import.
func (c *cmd) fillLinearExtras(ctx context.Context, lp *linearProject, plan linearPlan, res *linearAPIResult) error {
	keyOf := func(n int64) string { return fmt.Sprintf("%s-%d", lp.Key, n) }
	refused := func(err error) (string, bool) {
		if ce, ok := errors.AsType[*client.Error](err); ok && ce.Status == http.StatusUnprocessableEntity {
			return strings.TrimSuffix(ce.Error(), "."), true
		}
		return "", false
	}
	res.Comments, res.References = 0, 0
	for _, is := range plan.issues {
		path := "/api/v1/tickets/" + url.PathEscape(keyOf(is.number))
		for _, body := range is.x.comments {
			if err := c.call(ctx, "POST", path+"/comments", map[string]string{"body": body}, nil); err != nil {
				return fmt.Errorf("the import stopped at %s's comments: %w", keyOf(is.number), err)
			}
			res.Comments++
		}
		for _, r := range is.x.refs {
			body := map[string]string{"kind": "other", "target": r.target}
			if r.label != "" {
				body["label"] = r.label
			}
			err := c.call(ctx, "POST", path+"/refs", body, nil)
			if why, ok := refused(err); ok {
				res.NotCarried = append(res.NotCarried, fmt.Sprintf("%s: a reference Vaquero refused (%s)", is.x.ident, why))
				continue
			}
			if err != nil {
				return fmt.Errorf("the import stopped at %s's references: %w", keyOf(is.number), err)
			}
			res.References++
		}
	}
	idents := map[int64]string{}
	for _, is := range plan.issues {
		idents[is.number] = is.x.ident
	}
	for _, p := range plan.parents {
		err := c.call(ctx, "PATCH", "/api/v1/tickets/"+url.PathEscape(keyOf(p[0])), map[string]string{"parent": keyOf(p[1])}, nil)
		if why, ok := refused(err); ok {
			res.NotCarried = append(res.NotCarried, fmt.Sprintf("%s's parent %s: Vaquero refused it (%s)", idents[p[0]], idents[p[1]], why))
			continue
		}
		if err != nil {
			return fmt.Errorf("the import stopped at %s's parent: %w", keyOf(p[0]), err)
		}
		res.SubTickets++
	}
	for _, l := range plan.links {
		err := c.call(ctx, "POST", "/api/v1/tickets/"+url.PathEscape(keyOf(l.from))+"/links", map[string]string{"kind": l.kind, "to": keyOf(l.to)}, nil)
		if why, ok := refused(err); ok {
			res.NotCarried = append(res.NotCarried, fmt.Sprintf("%s %s %s: Vaquero refused the link (%s)", idents[l.from], l.kind, idents[l.to], why))
			continue
		}
		if err != nil {
			return fmt.Errorf("the import stopped at %s's links: %w", keyOf(l.from), err)
		}
		res.Links++
	}
	return nil
}

// printLinearAPI is an API import's summary, or a dry run's.
func printLinearAPI(w io.Writer, res linearAPIResult) {
	verb, add := "Imported", "Added"
	if res.DryRun {
		fmt.Fprintln(w, "Dry run: nothing was written to Vaquero.")
		verb, add = "Would import", "Would add"
	}
	if res.Snapshot != "" {
		fmt.Fprintf(w, "Saved a snapshot first: %s.\n", res.Snapshot)
	}
	for _, p := range res.Projects {
		news := ""
		if p.Created {
			news = ", a new project"
		}
		fmt.Fprintf(w, "%s %s from team %s into %s (%s)%s.\n", verb, count(p.Tickets, "ticket"), res.Team, p.Key, terminalSafe(p.Name), news)
		for _, s := range res.ByStatus {
			fmt.Fprintf(w, "  %s: %d\n", terminalSafe(s.Status), s.Tickets)
		}
		if len(p.NewStatuses) > 0 {
			var ss []string
			for _, s := range p.NewStatuses {
				ss = append(ss, terminalSafe(s.Name)+" ("+categoryWords(s.Category)+")")
			}
			if res.DryRun {
				fmt.Fprintf(w, "New statuses it would add to %s: %s.\n", p.Key, strings.Join(ss, ", "))
			} else {
				fmt.Fprintf(w, "New statuses in %s: %s.\n", p.Key, strings.Join(ss, ", "))
			}
		}
	}
	fmt.Fprintf(w, "%s %s, %s, %s and %s.\n", add, count(res.Comments, "comment"), count(res.Links, "link"),
		count(res.SubTickets, "sub-ticket"), count(res.References, "reference"))
	if res.Archived > 0 || len(res.NotCarried) > 0 {
		fmt.Fprintln(w, "Not carried:")
		if res.Archived > 0 {
			fmt.Fprintf(w, "  %s, archived in Linear\n", count(res.Archived, "issue"))
		}
		for _, s := range res.NotCarried {
			fmt.Fprintf(w, "  %s\n", s)
		}
	}
	fmt.Fprintf(w, "Not read from Linear: %s. Files aren't downloaded: attachments become references, and uploads stay links to Linear.\n",
		strings.Join(res.NotRead, ", "))
}

// linearKey is Linear's API key: from the key file when one is given,
// else LINEAR_API_KEY. No message names the key.
func linearKey(file string, given bool) (string, error) {
	var key string
	if given {
		st, err := os.Lstat(file)
		if err != nil {
			return "", notImported{fmt.Errorf("can't read the key file %s: %w", file, errUnwrapped(err))}
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", notImported{fmt.Errorf("the key file %s is a symbolic link; give the file itself", file)}
		}
		if !st.Mode().IsRegular() {
			return "", notImported{fmt.Errorf("the key file %s isn't a regular file", file)}
		}
		// O_NOFOLLOW: a link put in its place since the look is refused too.
		f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return "", notImported{fmt.Errorf("can't read the key file %s: %w", file, errUnwrapped(err))}
		}
		defer f.Close()
		if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
			return "", notImported{fmt.Errorf("the key file %s isn't a regular file", file)}
		}
		b, err := io.ReadAll(io.LimitReader(f, 4096))
		if err != nil {
			return "", notImported{fmt.Errorf("can't read the key file %s: %w", file, errUnwrapped(err))}
		}
		if key = strings.TrimSpace(string(b)); key == "" {
			return "", notImported{fmt.Errorf("the key file %s is empty", file)}
		}
	} else if key = strings.TrimSpace(os.Getenv("LINEAR_API_KEY")); key == "" {
		return "", usageError{usage: linearUsage, hint: "--team needs Linear's API key: set LINEAR_API_KEY, or give --key-file PATH"}
	}
	if strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return "", notImported{errors.New("the API key has spaces or other characters a key doesn't have; check it")}
	}
	return key, nil
}

// linearClient sends GraphQL requests to Linear with the key.
type linearClient struct {
	key, endpoint string
	hc            *http.Client
}

// linearAnswer is a GraphQL answer.
type linearAnswer struct {
	Data   json.RawMessage `json:"data"`
	Errors []linearError   `json:"errors"`
}

// linearError is one of an answer's errors.
type linearError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

// errLinearKey is a key Linear refused.
var errLinearKey = message("Linear refused the API key; check LINEAR_API_KEY or the key file, and that the key can read the team")

// query sends one query and decodes its data into out.
func (l *linearClient) query(ctx context.Context, q string, vars map[string]any, out any) error {
	u, err := url.Parse(l.endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return message("Linear's endpoint isn't an https address")
	}
	body, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", l.key)
	resp, err := l.hc.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return fmt.Errorf("can't reach Linear: %s", l.clean(err.Error()))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("can't read Linear's answer: %s", l.clean(err.Error()))
	}
	var ans linearAnswer
	jsonErr := json.Unmarshal(raw, &ans)
	limited := resp.StatusCode == http.StatusTooManyRequests ||
		slices.ContainsFunc(ans.Errors, func(e linearError) bool { return e.Extensions.Code == "RATELIMITED" })
	switch {
	case limited:
		wait := ""
		if s, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && s > 0 {
			wait = fmt.Sprintf(" in %s", count(s, "second"))
		}
		return message(fmt.Sprintf("Linear's rate limit for this key was reached; try again%s", wait))
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errLinearKey
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return message(fmt.Sprintf("Linear answered with a redirect (HTTP %d), which the import doesn't follow", resp.StatusCode))
	case len(ans.Errors) > 0:
		return message(fmt.Sprintf("Linear refused the request: %s", l.clean(ans.Errors[0].Message)))
	case resp.StatusCode != http.StatusOK:
		return message(fmt.Sprintf("Linear answered HTTP %d", resp.StatusCode))
	case jsonErr != nil || len(ans.Data) == 0 || string(ans.Data) == "null":
		return message("Linear's answer isn't one the import can read")
	}
	if err := json.Unmarshal(ans.Data, out); err != nil {
		return message("Linear's answer isn't one the import can read")
	}
	return nil
}

// clean is text from Linear or the network made safe for a message: the
// key taken out, control characters dropped, one line, at most 200
// characters.
func (l *linearClient) clean(s string) string {
	if l.key != "" {
		s = strings.ReplaceAll(s, l.key, "[key]")
	}
	s = strings.Join(strings.Fields(terminalSafe(s)), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return strings.TrimSuffix(s, ".")
}

// The Linear answer's shapes.
type (
	lnPageInfo struct {
		HasNextPage bool    `json:"hasNextPage"`
		EndCursor   *string `json:"endCursor"`
	}
	lnConn[T any] struct {
		PageInfo lnPageInfo `json:"pageInfo"`
		Nodes    []T        `json:"nodes"`
	}
	lnName    struct{ Name *string }
	lnLabel   struct{ Name string }
	lnIdent   struct{ Identifier string }
	lnComment struct {
		Body         string  `json:"body"`
		CreatedAt    string  `json:"createdAt"`
		User         *lnName `json:"user"`
		BotActor     *lnName `json:"botActor"`
		ExternalUser *lnName `json:"externalUser"`
	}
	lnRelation struct {
		Type         string  `json:"type"`
		RelatedIssue lnIdent `json:"relatedIssue"`
	}
	lnAttachment struct{ Title, URL string }
	lnIssue      struct {
		ID          string  `json:"id"`
		Identifier  string  `json:"identifier"`
		Title       string  `json:"title"`
		Description *string `json:"description"`
		Priority    float64 `json:"priority"`
		URL         string  `json:"url"`
		ArchivedAt  *string `json:"archivedAt"`
		State       struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"state"`
		Parent      *lnIdent             `json:"parent"`
		Assignee    *lnName              `json:"assignee"`
		Labels      lnConn[lnLabel]      `json:"labels"`
		Comments    lnConn[lnComment]    `json:"comments"`
		Relations   lnConn[lnRelation]   `json:"relations"`
		Attachments lnConn[lnAttachment] `json:"attachments"`
	}
)

// The queries. Connection fields are constants; every value read from the
// command line or Linear goes in as a variable.
const (
	lnPage           = "pageInfo { hasNextPage endCursor }"
	lnLabelFields    = "name"
	lnCommentFields  = "body createdAt user { name } botActor { name } externalUser { name }"
	lnRelationFields = "type relatedIssue { identifier }"
	lnAttachFields   = "title url"
	lnTeamQuery      = `query Team($key: String!) { teams(filter: {key: {eq: $key}}) { nodes { id key name } } }`
)

var lnIssuesQuery = fmt.Sprintf(`query Issues($team: String!, $after: String) { team(id: $team) { issues(first: %d, after: $after, includeArchived: true) { %s nodes {
 id identifier title description priority url archivedAt state { name type } parent { identifier } assignee { name }
 labels(first: %[3]d) { %[2]s nodes { %[4]s } }
 comments(first: %[3]d) { %[2]s nodes { %[5]s } }
 relations(first: %[3]d) { %[2]s nodes { %[6]s } }
 attachments(first: %[3]d) { %[2]s nodes { %[7]s } } } } } }`,
	linearIssuePage, lnPage, linearNestedPage, lnLabelFields, lnCommentFields, lnRelationFields, lnAttachFields)

// lnMoreQuery reads one issue's connection past its first page.
func lnMoreQuery(conn, fields string) string {
	return fmt.Sprintf(`query More($id: String!, $after: String) { issue(id: $id) { %s(first: %d, after: $after) { %s nodes { %s } } } }`,
		conn, linearMorePage, lnPage, fields)
}

// next is the cursor for the page after p, or an error when Linear says
// there is one and gives none, or gives the cursor it gave before.
func (p lnPageInfo) next(prev string) (string, error) {
	if p.EndCursor == nil || *p.EndCursor == "" {
		return "", message("Linear said there was another page and gave no cursor for it")
	}
	if *p.EndCursor == prev {
		return "", message("Linear gave the same page cursor twice")
	}
	return *p.EndCursor, nil
}

// lnMore reads the rest of an issue's connection into c.
func lnMore[T any](ctx context.Context, l *linearClient, id, conn, fields string, c *lnConn[T]) error {
	after := ""
	for range linearMaxPages {
		if !c.PageInfo.HasNextPage {
			return nil
		}
		var err error
		if after, err = c.PageInfo.next(after); err != nil {
			return err
		}
		var out struct {
			Issue map[string]lnConn[T] `json:"issue"`
		}
		if err := l.query(ctx, lnMoreQuery(conn, fields), map[string]any{"id": id, "after": after}, &out); err != nil {
			return err
		}
		page, ok := out.Issue[conn]
		if !ok {
			return message("Linear's answer isn't one the import can read")
		}
		c.Nodes = append(c.Nodes, page.Nodes...)
		c.PageInfo = page.PageInfo
	}
	return message("Linear's pages never ended")
}

// readTeam reads the team and all its issues, every page, and checks them.
func (l *linearClient) readTeam(ctx context.Context, key string) (linearPlan, error) {
	var teams struct {
		Teams struct {
			Nodes []struct{ ID, Key, Name string } `json:"nodes"`
		} `json:"teams"`
	}
	if err := l.query(ctx, lnTeamQuery, map[string]any{"key": key}, &teams); err != nil {
		return linearPlan{}, err
	}
	i := slices.IndexFunc(teams.Teams.Nodes, func(t struct{ ID, Key, Name string }) bool { return strings.EqualFold(t.Key, key) })
	if i < 0 {
		return linearPlan{}, message(fmt.Sprintf("Linear has no team %s that this key can read", key))
	}
	team := teams.Teams.Nodes[i]
	var raw []lnIssue
	after := ""
	for page := 0; ; page++ {
		if page == linearMaxPages {
			return linearPlan{}, message("Linear's pages never ended")
		}
		vars := map[string]any{"team": team.ID, "after": nil}
		if after != "" {
			vars["after"] = after
		}
		var out struct {
			Team *struct {
				Issues lnConn[lnIssue] `json:"issues"`
			} `json:"team"`
		}
		if err := l.query(ctx, lnIssuesQuery, vars, &out); err != nil {
			return linearPlan{}, err
		}
		if out.Team == nil {
			return linearPlan{}, message("Linear's answer isn't one the import can read")
		}
		raw = append(raw, out.Team.Issues.Nodes...)
		if !out.Team.Issues.PageInfo.HasNextPage {
			break
		}
		var err error
		if after, err = out.Team.Issues.PageInfo.next(after); err != nil {
			return linearPlan{}, err
		}
	}
	for i := range raw {
		is := &raw[i]
		if is.ArchivedAt != nil {
			continue
		}
		for _, err := range []error{
			lnMore(ctx, l, is.ID, "labels", lnLabelFields, &is.Labels),
			lnMore(ctx, l, is.ID, "comments", lnCommentFields, &is.Comments),
			lnMore(ctx, l, is.ID, "relations", lnRelationFields, &is.Relations),
			lnMore(ctx, l, is.ID, "attachments", lnAttachFields, &is.Attachments),
		} {
			if err != nil {
				return linearPlan{}, err
			}
		}
	}
	return linearPlanFor(strings.ToUpper(team.Key), team.Name, raw)
}

// linearPlanFor checks the issues read and plans what to make. Every
// problem core would refuse stops the import before anything is written; at
// most ten are listed.
func linearPlanFor(team, name string, raw []lnIssue) (linearPlan, error) {
	plan := linearPlan{team: team, name: strings.TrimSpace(norm.NFC.String(name))}
	if n := len([]rune(plan.name)); n == 0 || n > 120 || core.HasFormat(plan.name) {
		plan.name = team
	}
	var problems []string
	bad := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }
	seen := map[string]bool{}
	for _, r := range raw {
		if r.ArchivedAt != nil {
			plan.archived++
			continue
		}
		m := linearID.FindStringSubmatch(strings.TrimSpace(r.Identifier))
		if m == nil || !strings.EqualFold(m[1], team) {
			bad("%q isn't an issue ID of team %s", r.Identifier, team)
			continue
		}
		is := linearIssue{team: plan.name, key: team, typed: true}
		is.number, _ = strconv.ParseInt(m[2], 10, 64)
		ref := fmt.Sprintf("%s-%d", team, is.number)
		if seen[ref] {
			bad("%s came twice", ref)
			continue
		}
		seen[ref] = true
		is.title = norm.NFC.String(strings.TrimSpace(r.Title))
		if r.Description != nil {
			is.body = norm.NFC.String(*r.Description)
		}
		if r.Assignee != nil && r.Assignee.Name != nil {
			if who := strings.TrimSpace(norm.NFC.String(*r.Assignee.Name)); who != "" {
				line := "Assigned in Linear to " + who + "."
				if strings.TrimSpace(is.body) == "" {
					is.body = line
				} else {
					is.body = strings.TrimRight(is.body, "\n") + "\n\n" + line
				}
			}
		}
		linearCheck(ref, is.title, is.body, bad)
		is.status = strings.TrimSpace(norm.NFC.String(r.State.Name))
		switch n := len([]rune(is.status)); {
		case n == 0:
			bad("%s has no status", ref)
		case n > 40:
			bad("%s's status is longer than 40 characters, the most a status has", ref)
		case core.HasFormat(is.status):
			bad("%s's status has hidden control characters", ref)
		}
		cat, ok := linearStateCategories[r.State.Type]
		if !ok {
			bad("%s's status type %q isn't one Linear documents", ref, r.State.Type)
		}
		is.category = cat
		if p := int64(r.Priority); float64(p) != r.Priority || p < 0 || p > 4 {
			bad("%s's priority %v isn't one Linear documents (0 to 4)", ref, r.Priority)
		} else {
			is.priority = p
		}
		var labels []string
		for _, lb := range r.Labels.Nodes {
			labels = append(labels, norm.NFC.String(lb.Name))
		}
		is.labels = linearLabels(labels, bad)
		x := &linearExtra{id: r.ID, ident: ref}
		if r.Parent != nil {
			x.parent = strings.TrimSpace(r.Parent.Identifier)
		}
		comments := slices.Clone(r.Comments.Nodes)
		slices.SortStableFunc(comments, func(a, b lnComment) int { return linearTime(a.CreatedAt).Compare(linearTime(b.CreatedAt)) })
		for _, cm := range comments {
			body := linearComment(cm)
			switch {
			case len([]rune(body)) > 20000:
				bad("a comment on %s is longer than 20,000 characters, the most a comment has", ref)
			case core.HasControl(body):
				bad("a comment on %s has hidden control characters", ref)
			default:
				x.comments = append(x.comments, body)
			}
		}
		for _, rel := range r.Relations.Nodes {
			x.relations = append(x.relations, linearRelation{kind: rel.Type, to: strings.TrimSpace(rel.RelatedIssue.Identifier)})
		}
		targets := map[string]bool{}
		addRef := func(target, label, what string) {
			target = strings.TrimSpace(target)
			switch {
			case !linearURL(target):
				plan.notCarried = append(plan.notCarried, ref+": "+what+" whose address isn't an http or https URL")
			case targets[target]:
			default:
				targets[target] = true
				label = strings.TrimSpace(norm.NFC.String(label))
				if core.HasFormat(label) {
					label = ""
				}
				if r := []rune(label); len(r) > core.MaxRefLabel {
					label = strings.TrimSpace(string(r[:core.MaxRefLabel-1])) + "…"
				}
				x.refs = append(x.refs, linearRef{target: target, label: label})
			}
		}
		addRef(r.URL, ref+" in Linear", "its Linear page")
		for _, a := range r.Attachments.Nodes {
			addRef(a.URL, a.Title, "an attachment")
		}
		is.x = x
		plan.issues = append(plan.issues, is)
	}
	if len(problems) > 0 {
		if len(problems) > 10 {
			problems = append(problems[:10], fmt.Sprintf("and %d more", len(problems)-10))
		}
		return plan, fmt.Errorf("team %s can't be imported: %s", team, strings.Join(problems, "; "))
	}
	if len(plan.issues) == 0 {
		if plan.archived > 0 {
			return plan, fmt.Errorf("team %s has no issues but archived ones (%d)", team, plan.archived)
		}
		return plan, fmt.Errorf("team %s has no issues", team)
	}
	slices.SortFunc(plan.issues, func(a, b linearIssue) int { return int(a.number - b.number) })
	in := map[string]int64{}
	for _, is := range plan.issues {
		in[is.x.ident] = is.number
		plan.comments += len(is.x.comments)
		plan.refs += len(is.x.refs)
	}
	// canonical is an identifier as KEY-N, or "" when it isn't one.
	canonical := func(s string) string {
		m := linearID.FindStringSubmatch(s)
		if m == nil {
			return ""
		}
		n, _ := strconv.ParseInt(m[2], 10, 64)
		return fmt.Sprintf("%s-%d", strings.ToUpper(m[1]), n)
	}
	related := map[[2]int64]bool{} // relates, either way round
	planned := map[linearLink]bool{}
	for _, is := range plan.issues {
		ref := is.x.ident
		if is.x.parent != "" {
			p := canonical(is.x.parent)
			if n, ok := in[p]; ok {
				plan.parents = append(plan.parents, [2]int64{is.number, n})
			} else if p != "" {
				plan.notCarried = append(plan.notCarried, fmt.Sprintf("%s's parent %s, which isn't in this import", ref, p))
			} else {
				plan.notCarried = append(plan.notCarried, ref+"'s parent, whose ID isn't one like ENG-123")
			}
		}
		for _, rel := range is.x.relations {
			to := canonical(rel.to)
			words, known := linearRelWords[rel.kind]
			kind := linearLinkKinds[rel.kind]
			n, inImport := in[to]
			switch {
			case !known:
				plan.notCarried = append(plan.notCarried, ref+": a relation of a type Linear doesn't document")
			case to == "":
				plan.notCarried = append(plan.notCarried, fmt.Sprintf("%s %s an issue whose ID isn't one like ENG-123", ref, words))
			case kind == "":
				plan.notCarried = append(plan.notCarried, fmt.Sprintf("%s %s %s: Vaquero has no such link", ref, words, to))
			case !inImport:
				plan.notCarried = append(plan.notCarried, fmt.Sprintf("%s %s %s, which isn't in this import", ref, words, to))
			case n == is.number:
			default:
				l := linearLink{from: is.number, to: n, kind: kind}
				pair := [2]int64{min(l.from, l.to), max(l.from, l.to)}
				if planned[l] || kind == "relates" && related[pair] {
					continue
				}
				planned[l] = true
				if kind == "relates" {
					related[pair] = true
				}
				plan.links = append(plan.links, l)
			}
		}
	}
	return plan, nil
}

// linearTime is a Linear DateTime, zero when it can't be read.
func linearTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// linearComment is a comment as posted: who wrote it in Linear and when,
// then its text.
func linearComment(cm lnComment) string {
	who := "Someone"
	for _, n := range []*lnName{cm.User, cm.BotActor, cm.ExternalUser} {
		if n != nil && n.Name != nil && strings.TrimSpace(*n.Name) != "" {
			who = strings.TrimSpace(*n.Name)
			break
		}
	}
	head := who + " wrote in Linear"
	if t := linearTime(cm.CreatedAt); !t.IsZero() {
		head += " on " + timefmt.DisplayUTC(t)
	}
	return norm.NFC.String(head + ":\n\n" + strings.TrimSpace(cm.Body))
}

// linearURL reports whether s is an address a reference takes: http or
// https, a host, no user name or password, within core's length.
func linearURL(s string) bool {
	if s == "" || len([]rune(s)) > core.MaxRefTarget || core.HasFormat(s) {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Hostname() != "" && u.User == nil
}
