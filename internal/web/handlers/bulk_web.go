package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// TicketsBulk is POST /tickets/bulk (VAQ-179, AB-R12, AB-R13): the list's
// bulk bar. The form is ticket (repeated KEY@version, the version the row
// was drawn at), set (one change: status:NAME, priority:N, assignee:ID or
// assignee: to clear it, milestone:NAME or milestone:none, add_tag:NAME,
// remove_tag:NAME) and return (a local path). One item per ticket goes
// through checkBulk and runBulk, the code POST /api/v1/tickets/bulk runs,
// as the owner acting directly; items are independent, and a stale row
// fails alone. With htmx the answer is 204 and a vq:bulk-done trigger; else
// a 303 to return with the message as a toast.
func TicketsBulk(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		msg, failed, bad := bulkWeb(r, d)
		hx := r.Header.Get("HX-Request") == "true"
		if hx {
			if failed == nil {
				failed = []string{}
			}
			b, _ := json.Marshal(map[string]any{"vq:bulk-done": map[string]any{"message": msg, "error": bad, "failed": failed}})
			w.Header().Set("HX-Trigger", string(b))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		kind := flash.Success
		if bad {
			kind = flash.Error
		}
		redirectWithFlash(w, r, kind, msg, localReturn(r.PostFormValue("return")))
	}
}

// localReturn is a path on this site, else the home page.
func localReturn(to string) string {
	if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") || strings.ContainsRune(to, '\\') || strings.IndexFunc(to, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return "/"
	}
	return to
}

// bulkWeb runs the form and says how it went: the toast's words, the keys
// that failed, and whether it is an error toast (anything failed, or
// nothing could run).
func bulkWeb(r *http.Request, d Deps) (msg string, failed []string, bad bool) {
	tickets := r.PostForm["ticket"]
	if len(tickets) == 0 {
		return "Select tickets to change.", nil, true
	}
	if len(tickets) > maxBulk {
		return fmt.Sprintf("Select at most %d tickets.", maxBulk), nil, true
	}
	up, ok := bulkUpdate(r, d, r.PostFormValue("set"))
	if !ok {
		return "Choose what to change.", nil, true
	}
	items := make([]bulkItem, 0, len(tickets))
	for _, t := range tickets {
		key, ver, found := strings.Cut(t, "@")
		v, err := strconv.ParseInt(ver, 10, 64)
		if !found || err != nil || v <= 0 {
			return "Select tickets to change.", nil, true
		}
		u := up
		items = append(items, bulkItem{Key: key, Version: v, Update: &u})
	}
	if fields := checkBulk(items); len(fields) > 0 {
		return "Select tickets to change.", nil, true
	}
	results := runBulk(r.Context(), d, d.Actor, items)
	var first string
	var warn string
	for _, res := range results {
		if res.Error != nil {
			if first == "" {
				first = res.Key + ": " + res.Error.Message
			}
			failed = append(failed, res.Key)
		} else if warn == "" {
			warn = res.Warning
		}
	}
	n, done := len(results), len(results)-len(failed)
	switch {
	case len(failed) == 0:
		msg = "Changed " + countTickets(done) + "."
		if warn != "" {
			msg += " " + warn
		}
		return msg, nil, false
	default:
		msg = fmt.Sprintf("Changed %d of %s. %s", done, countTickets(n), first)
		if len(failed) > 1 {
			msg += fmt.Sprintf(" (%d more)", len(failed)-1)
		}
		return msg, failed, true
	}
}

// countTickets is "1 ticket" or "3 tickets".
func countTickets(n int) string {
	if n == 1 {
		return "1 ticket"
	}
	return fmt.Sprintf("%d tickets", n)
}

// bulkUpdate is the one update a set names, in the API's own terms (names
// are resolved per project by the shared code); false for a set it doesn't
// know. An assignee arrives as the actor's id and goes as its name.
func bulkUpdate(r *http.Request, d Deps, set string) (ticketRequest, bool) {
	field, val, found := strings.Cut(set, ":")
	var u ticketRequest
	if !found || (val == "" && field != "assignee") {
		return u, false
	}
	switch field {
	case "status":
		u.Status = &val
	case "priority":
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return u, false
		}
		u.Priority = &n
	case "assignee":
		name := ""
		if val != "" {
			a, err := d.R.GetActor(r.Context(), val)
			if err != nil {
				return u, false
			}
			name = a.Name
		}
		u.Assignee = &name
	case "milestone":
		if val == "none" {
			val = ""
		}
		u.Milestone = &val
	case "add_tag":
		u.AddTags = []string{val}
	case "remove_tag":
		u.RemoveTags = []string{val}
	default:
		return u, false
	}
	return u, true
}

// bulkBar is the bulk bar's choices for a list over covered (AB-R13): the
// statuses and open milestones as names, distinct across the projects (in
// the order the first project has them), the list's tags, and the owner
// and the agents to assign to. It reads each project's statuses and
// milestones once, and the actors once. back is the list's canonical
// address, where a post without htmx returns.
func bulkBar(r *http.Request, d Deps, covered []gen.Project, tags []string, back string) (templates.BulkBarView, error) {
	ctx := r.Context()
	v := templates.BulkBarView{Tags: tags, Spanning: len(covered) != 1, Return: back}
	seenS, seenM := map[string]bool{}, map[string]bool{}
	for _, p := range covered {
		ss, err := d.R.ListStatuses(ctx, p.ID)
		if err != nil {
			return v, err
		}
		for _, s := range ss {
			if k := strings.ToLower(s.Name); !seenS[k] {
				seenS[k] = true
				v.Statuses = append(v.Statuses, s.Name)
			}
		}
		ms, err := d.R.ListMilestones(ctx, p.ID)
		if err != nil {
			return v, err
		}
		for _, m := range ms {
			if k := strings.ToLower(m.Name); !m.ClosedAt.Valid && !seenM[k] {
				seenM[k] = true
				v.Milestones = append(v.Milestones, m.Name)
			}
		}
	}
	actors, err := d.R.ListActors(ctx)
	if err != nil {
		return v, err
	}
	v.Assignees = []templates.Option{{Value: "", Label: "Unassigned"}}
	for _, a := range actors {
		v.Assignees = append(v.Assignees, templates.Option{Value: a.ID, Label: core.ActorName(a)})
	}
	return v, nil
}
