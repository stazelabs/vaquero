package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// criterionKey is a criterion's name in text: "AC-3".
func criterionKey(n int64) string { return "AC-" + strconv.FormatInt(n, 10) }

// parseCriterion reads a criterion's number from "3" or "AC-3" (any case);
// false for anything else.
func parseCriterion(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 3 && strings.EqualFold(s[:3], "AC-") {
		s = s[3:]
	}
	if s == "" || s[0] < '0' || s[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

// noCriterion is the 404 for a criterion the ticket hasn't got (or has
// removed): "No criterion AC-9 on VAQ-12."
func noCriterion(raw string, n int64, key string) *api.Failure {
	name := strings.TrimSpace(raw)
	if n > 0 {
		name = criterionKey(n)
	}
	return api.NotFound("No criterion " + name + " on " + key + ".")
}

// criteriaOf is t's acceptance criteria, removed ones left out, by number,
// each with its evidence oldest first, people by their shown names. With
// withChecks each piece of evidence is checked (evidenceChecks): the
// caller then holds a git batch slot (or passes withChecks false and
// fills the checks itself).
func criteriaOf(ctx context.Context, d Deps, p gen.Project, t gen.Ticket, withChecks bool) ([]api.Criterion, error) {
	rows, err := d.R.ListCriteria(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("list criteria: %w", err)
	}
	evs, err := d.R.ListCriterionEvidence(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("list evidence: %w", err)
	}
	ids := map[string]bool{}
	for _, r := range rows {
		ids[r.UpdatedBy] = true
	}
	for _, e := range evs {
		ids[e.AddedBy] = true
	}
	names, err := actorNames(ctx, d, ids)
	if err != nil {
		return nil, err
	}
	out := []api.Criterion{}
	at := map[int64]int{}
	for _, r := range rows {
		if r.State == core.CriterionRemoved {
			continue
		}
		at[r.Number] = len(out)
		out = append(out, api.Criterion{Number: r.Number, Key: criterionKey(r.Number), Text: r.Text, Form: r.Form, State: r.State,
			Evidence: []api.EvidenceItem{}, UpdatedBy: names[r.UpdatedBy], UpdatedAt: r.UpdatedAt})
	}
	// Every piece of evidence in one list, checked in one pass.
	var flat []api.EvidenceItem
	var owner []int
	for _, e := range evs {
		i, ok := at[e.Number]
		if !ok {
			continue
		}
		flat = append(flat, api.EvidenceItem{Kind: e.Kind, Target: e.Target, By: names[e.AddedBy], At: e.AddedAt})
		owner = append(owner, i)
	}
	if withChecks {
		if err := evidenceChecks(ctx, d, p, flat); err != nil {
			return nil, err
		}
	}
	for j, it := range flat {
		out[owner[j]].Evidence = append(out[owner[j]].Evidence, it)
	}
	return out, nil
}

// actorNames is each actor's shown name by id, in one read.
func actorNames(ctx context.Context, d Deps, ids map[string]bool) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	as, err := d.R.ListActorsByIDs(ctx, list)
	if err != nil {
		return nil, fmt.Errorf("criteria actors: %w", err)
	}
	for _, a := range as {
		out[a.ID] = core.ActorName(a)
	}
	return out, nil
}

// criteriaCounts is each ticket's criteria count by id, in one read; a
// ticket with none has no entry (so its answer leaves criteria out).
func criteriaCounts(ctx context.Context, d Deps, ids []string) (map[string]*api.CriteriaCount, error) {
	out := map[string]*api.CriteriaCount{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.R.CriteriaCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("criteria counts: %w", err)
	}
	for _, r := range rows {
		if r.Total > 0 {
			out[r.TicketID] = &api.CriteriaCount{Done: r.MetOrWaived, Total: r.Total}
		}
	}
	return out, nil
}

// openCriteriaWarning is the warning on a move into review or done with n
// of a ticket's m criteria open: "2 of 5 acceptance criteria aren't met.",
// "1 of 1 acceptance criterion isn't met."
func openCriteriaWarning(n, m int64) string {
	noun, verb := "acceptance criteria", "aren't"
	if m == 1 {
		noun = "acceptance criterion"
	}
	if n == 1 {
		verb = "isn't"
	}
	return fmt.Sprintf("%d of %d %s %s met.", n, m, noun, verb)
}

// moveCriteriaWarning is what a move's answer says when it left t in an
// in-review or done status with criteria open (openCriteriaWarning), ""
// otherwise. The web's moves say it the same way (Task 5: pass t as the
// move returned it, show the words as the toast's warning).
func moveCriteriaWarning(ctx context.Context, d Deps, t gen.Ticket) (string, error) {
	st, err := d.R.GetStatus(ctx, t.StatusID)
	if err != nil {
		return "", fmt.Errorf("move warning status: %w", err)
	}
	if st.Category != "in_review" && st.Category != "done" {
		return "", nil
	}
	counts, err := criteriaCounts(ctx, d, []string{t.ID})
	if err != nil {
		return "", err
	}
	c := counts[t.ID]
	if c == nil || c.Done >= c.Total {
		return "", nil
	}
	return openCriteriaWarning(c.Total-c.Done, c.Total), nil
}

// APICriteria is GET /api/v1/tickets/{ticket}/criteria: the ticket's
// criteria with their evidence, each piece checked. Checking tests and
// commits takes a git batch: 503 with Retry-After when none is free.
func APICriteria(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := apiTicket(w, r, d)
		if !ok {
			return
		}
		out, err := criteriaOf(r.Context(), d, p, t, false)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		ok, err = checkAll(r.Context(), d, p, out, true)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		if !ok {
			refuseBusy(w)
			api.WriteFailure(w, api.Fail(http.StatusServiceUnavailable, "busy", gitBusyAPI))
			return
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}

// checkAll checks every criterion's evidence in one pass, taking a git
// batch slot when git is needed (none without a repository: that answers
// "No repository set." with no git). With none free it reports false when
// refuse, else leaves tests and commits unchecked, saying the repository
// is busy. A database error is returned, with cs left as it was.
func checkAll(ctx context.Context, d Deps, p gen.Project, cs []api.Criterion, refuse bool) (bool, error) {
	var flat []api.EvidenceItem
	for _, c := range cs {
		flat = append(flat, c.Evidence...)
	}
	busy := false
	if p.RepoPath != "" && needsGit(flat) {
		release, ok := d.GitGate.try()
		switch {
		case ok:
			defer release()
		case refuse:
			return false, nil
		default:
			busy = true
			p.RepoPath = "" // no git: reviews and notes only
		}
	}
	if err := evidenceChecks(ctx, d, p, flat); err != nil {
		return false, err
	}
	k := 0
	for i := range cs {
		for j := range cs[i].Evidence {
			ev := flat[k]
			k++
			if busy && (ev.Kind == core.EvidenceTest || ev.Kind == core.EvidenceCommit) {
				ev.Check = checkBusy
			}
			cs[i].Evidence[j] = ev
		}
	}
	return true, nil
}

// criterionChange is a criterion's change: its new state, evidence and
// note, as POST /api/v1/tickets/{ticket}/criteria/{n} takes it.
type criterionChange struct {
	State    string          `json:"state"`
	Evidence []core.Evidence `json:"evidence"`
	Note     string          `json:"note"`
}

// bulkCriterion is a bulk item's criterion change, naming the criterion
// ("AC-3" or "3").
type bulkCriterion struct {
	Criterion string `json:"criterion"`
	criterionChange
}

// setCriterion makes one criterion change through core as by, mapping a
// missing criterion to noCriterion's 404. key names the ticket in it.
func setCriterion(ctx context.Context, d Deps, by string, t gen.Ticket, key, raw string, in criterionChange) (gen.Criterion, *api.Failure, error) {
	n, ok := parseCriterion(raw)
	if !ok {
		return gen.Criterion{}, noCriterion(raw, 0, key), nil
	}
	c, err := d.Core.SetCriterion(ctx, by, t.ID, n, strings.ToLower(strings.TrimSpace(in.State)), in.Evidence, in.Note)
	if errors.Is(err, core.ErrNotFound) {
		return c, noCriterion(raw, n, key), nil
	}
	if err != nil {
		return c, api.FromCore(err, nil), err
	}
	return c, nil, nil
}

// APICriterionUpdate is POST /api/v1/tickets/{ticket}/criteria/{n}
// {state, evidence: [{kind, target}], note}: {n} is 3 or AC-3, any case.
// Answers with the criterion as it is now, its evidence checked (a test or
// commit is left unchecked, saying so, when the repository is busy).
func APICriterionUpdate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := apiTicket(w, r, d)
		if !ok {
			return
		}
		var in criterionChange
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		key := ticketKey(p, t.Number)
		row, f, err := setCriterion(r.Context(), d, apiActor(r).ID, t, key, chi.URLParam(r, "n"), in)
		if f != nil {
			apiFail(w, r, d, f, err)
			return
		}
		all, err := criteriaOf(r.Context(), d, p, t, false)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		for _, c := range all {
			if c.Number == row.Number {
				// The change is made; a check that can't be read is still a
				// 500, as no piece of evidence could say why it is unchecked.
				one := []api.Criterion{c}
				if _, err := checkAll(r.Context(), d, p, one, false); err != nil {
					apiFail(w, r, d, api.Internal(), err)
					return
				}
				api.WriteJSON(w, http.StatusOK, one[0])
				return
			}
		}
		apiFail(w, r, d, api.Internal(), fmt.Errorf("criterion %d of %s gone after its change", row.Number, key))
	}
}
