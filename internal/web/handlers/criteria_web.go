package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// criteriaPage is the ticket page's criteria part as the page draws it
// (VAQ-331): states and evidence from the database, reviews and notes
// checked, and no git. When a test or commit would need git, its check
// reads templates.CriteriaChecking and the part asks for itself on load
// (TicketCriteria), so the page never waits on git.
func criteriaPage(ctx context.Context, d Deps, p gen.Project, t gen.Ticket, key string, now time.Time) (templates.CriteriaView, error) {
	cs, err := criteriaOf(ctx, d, p, t, false)
	if err != nil {
		return templates.CriteriaView{}, err
	}
	var flat []api.EvidenceItem
	for _, c := range cs {
		flat = append(flat, c.Evidence...)
	}
	lazy := commitsWanted(d, p) && needsGit(flat)
	if lazy {
		p.RepoPath = "" // no git here: tests and commits wait for the part's own read
	}
	if err := evidenceChecks(ctx, d, p, flat); err != nil {
		return templates.CriteriaView{}, err
	}
	k := 0
	for i := range cs {
		for j := range cs[i].Evidence {
			ev := flat[k]
			k++
			if lazy && (ev.Kind == core.EvidenceTest || ev.Kind == core.EvidenceCommit) {
				ev.Check = templates.CriteriaChecking
			}
			cs[i].Evidence[j] = ev
		}
	}
	v := criteriaView(key, cs, now)
	v.Load = lazy
	return v, nil
}

// criteriaView is cs as the ticket page shows them.
func criteriaView(key string, cs []api.Criterion, now time.Time) templates.CriteriaView {
	v := templates.CriteriaView{Key: key}
	for _, c := range cs {
		for _, ev := range c.Evidence {
			if ev.Kind == core.EvidenceTest || ev.Kind == core.EvidenceCommit {
				v.Git = true
			}
		}
		row := templates.CriterionRow{Number: c.Number, Key: c.Key, State: c.State, Lines: strings.Split(c.Text, "\n")}
		if c.State == core.CriterionMet || c.State == core.CriterionWaived {
			v.Done++
		}
		if c.State == core.CriterionWaived {
			v.Waived++
		}
		for _, ev := range c.Evidence {
			at, _ := timefmt.Parse(ev.At)
			row.Evidence = append(row.Evidence, templates.EvidenceRow{Kind: ev.Kind, Target: ev.Target, By: ev.By, Ago: timefmt.Ago(at, now, nil), Checked: ev.Checked, Check: ev.Check})
		}
		v.Items = append(v.Items, row)
	}
	return v
}

// TicketCriteria is GET /t/{ticket}/criteria, the ticket page's criteria
// part with every piece of evidence checked: what its live refresh reads,
// and what the page asks for on load when a check needs git. Checking takes
// a git batch slot; with none free, tests and commits say the repository
// is busy and the part asks once more a moment later (VAQ-334); that
// retry's answer (?retry=1) doesn't ask again, and the next change does.
func TicketCriteria(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		cs, err := criteriaOf(r.Context(), d, p, t, false)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		if _, err := checkAll(r.Context(), d, p, cs, false); err != nil {
			serverError(w, r, d, err)
			return
		}
		v := criteriaView(ticketKey(p, t.Number), cs, d.Now())
		v.Retry = r.URL.Query().Get("retry") == "" && anyBusy(cs)
		renderPart(w, r, d, http.StatusOK, templates.CriteriaSection(v, false))
	}
}

// TicketCriterion is POST /t/{ticket}/criteria/{n}, the criteria part's
// forms, as the owner acting directly: state met with kind (test, commit,
// review or note) and target, open, or waived with a note. A note given as
// the evidence is the change's note. It answers 303 to the ticket's
// criteria with a toast; a refusal is an error toast.
func TicketCriterion(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := ticketFromURL(w, r, d)
		if !ok {
			return
		}
		key := ticketKey(p, t.Number)
		back := "/t/" + key + "#criteria"
		if err := r.ParseForm(); err != nil {
			redirectWithFlash(w, r, flash.Error, "That form couldn't be read.", back)
			return
		}
		state := strings.ToLower(strings.TrimSpace(r.PostForm.Get("state")))
		in := criterionChange{State: state, Note: strings.TrimSpace(r.PostForm.Get("note"))}
		if state == core.CriterionMet {
			kind := strings.ToLower(strings.TrimSpace(r.PostForm.Get("kind")))
			target := strings.TrimSpace(r.PostForm.Get("target"))
			switch {
			case target == "":
			case kind == core.EvidenceNote:
				in.Note = target
			default:
				in.Evidence = []core.Evidence{{Kind: kind, Target: target}}
			}
		}
		row, f, err := setCriterion(r.Context(), d, d.Actor.ID, t, key, chi.URLParam(r, "n"), in)
		if f != nil {
			if f.Status >= http.StatusInternalServerError {
				serverError(w, r, d, err)
				return
			}
			redirectWithFlash(w, r, flash.Error, f.Message, back)
			return
		}
		redirectWithFlash(w, r, flash.Success, criterionDone(criterionKey(row.Number), row.State), back)
	}
}

// criterionDone is a criterion change's toast: "AC-3 marked met.",
// "AC-3 reopened.", "AC-3 waived."
func criterionDone(key, state string) string {
	switch state {
	case core.CriterionMet:
		return key + " marked met."
	case core.CriterionWaived:
		return key + " waived."
	}
	return key + " reopened."
}

// anyBusy is whether some evidence went unchecked for a busy repository.
func anyBusy(cs []api.Criterion) bool {
	for _, c := range cs {
		for _, ev := range c.Evidence {
			if ev.Check == checkBusy {
				return true
			}
		}
	}
	return false
}
