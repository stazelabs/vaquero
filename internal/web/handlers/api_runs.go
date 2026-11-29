package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/runs"
	"github.com/stazelabs/vaquero/internal/units"
)

// runDTOs is each of a project's runs in want (every run when want is
// nil) as the API answers it, unmerged first as ListProjectRuns orders
// them. Tickets and models are read in fixed queries however many runs
// there are; withGit adds the repo's facts under statusTimeout, and
// git_problem says why it couldn't be read (VAQ-137, W-R6, W-R18).
func runDTOs(ctx context.Context, d Deps, p gen.Project, want map[string]bool, withGit bool) ([]api.Run, error) {
	rows, err := d.R.ListProjectRuns(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var list []gen.Run
	maker := map[string]string{}
	for _, r := range rows {
		if want != nil && !want[r.ID] {
			continue
		}
		list = append(list, gen.Run{ID: r.ID, ProjectID: r.ProjectID, Name: r.Name, Branch: r.Branch, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, MergedHead: r.MergedHead})
		name := r.MakerName
		if r.MakerDisplayName != "" {
			name = r.MakerDisplayName
		}
		maker[r.ID] = name
	}
	out := []api.Run{}
	if len(list) == 0 {
		return out, nil
	}
	gctx := ctx
	if withGit {
		var cancel context.CancelFunc
		gctx, cancel = context.WithTimeout(ctx, statusTimeout)
		defer cancel()
	}
	views, err := runs.Load(gctx, d.R, d.runGit(), p, list, withGit)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(list))
	for i, r := range list {
		ids[i] = r.ID
	}
	modelRows, err := d.R.ListRunModels(ctx, ids)
	if err != nil {
		return nil, err
	}
	models := map[[2]string][]string{}
	for _, m := range modelRows {
		k := [2]string{m.RunID, m.TicketID}
		models[k] = append(models[k], m.Model)
	}
	for _, v := range views {
		o := api.Run{
			Name: v.Run.Name, Project: p.Key, Branch: v.Run.Branch, State: string(v.State), Tickets: []api.RunTicket{},
			Head: v.ApprovedHead, Note: v.Note, GitProblem: v.GitProblem, CreatedBy: maker[v.Run.ID], CreatedAt: v.Run.CreatedAt,
		}
		if v.Run.MergedHead != "" {
			o.Head = v.Run.MergedHead
		}
		for _, t := range v.Tickets {
			o.Tickets = append(o.Tickets, api.RunTicket{Key: t.Key, Title: t.Title, Status: t.Status, Tier: t.Tier, Models: models[[2]string{v.Run.ID, t.ID}]})
		}
		out = append(out, o)
	}
	return out, nil
}

// writeRun answers run (one of p's) as it is now; withGit also reads the
// repo and lists the run's decisions.
func writeRun(w http.ResponseWriter, r *http.Request, d Deps, p gen.Project, run gen.Run, code int, withGit bool) {
	out, err := runDTOs(r.Context(), d, p, map[string]bool{run.ID: true}, withGit)
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return
	}
	if len(out) == 0 {
		api.WriteFailure(w, api.NotFound("That no longer exists."))
		return
	}
	if withGit {
		decs, err := d.R.ListRunDecisions(r.Context(), gen.ListRunDecisionsParams{ProjectID: p.ID, Name: run.Name})
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		for _, x := range decs {
			out[0].Decisions = append(out[0].Decisions, x.ID)
		}
	}
	api.WriteJSON(w, code, out[0])
}

// apiRun loads the {key} project and its {name} run, in any case; an
// unknown run is a 404.
func apiRun(w http.ResponseWriter, r *http.Request, d Deps) (gen.Project, gen.Run, bool) {
	p, ok := apiProject(w, r, d)
	if !ok {
		return p, gen.Run{}, false
	}
	name := pathName(r)
	run, err := core.ResolveRun(r.Context(), d.R, p.ID, name)
	if errors.Is(err, core.ErrNotFound) {
		api.WriteFailure(w, api.NotFound("No run "+units.Clip(strings.ToLower(strings.TrimSpace(name)), 80)+" in "+p.Key+"."))
		return p, run, false
	}
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return p, run, false
	}
	return p, run, true
}

// APIRuns is GET /api/v1/projects/{key}/runs: unmerged runs first, each
// with its state read from git when it can be.
func APIRuns(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		out, err := runDTOs(r.Context(), d, p, nil, true)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, api.Runs{Runs: out})
	}
}

// APIRun is GET /api/v1/projects/{key}/runs/{name}, with its decisions'
// ids.
func APIRun(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, run, ok := apiRun(w, r, d)
		if !ok {
			return
		}
		writeRun(w, r, d, p, run, http.StatusOK, true)
	}
}

// ticketIDs resolves ticket keys in field into ids, collecting a message
// for each unknown one.
func ticketIDs(n *names, field string, keys []string) []string {
	var ids []string
	for _, k := range keys {
		if id := n.ticket(field, k); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// APIRunCreate is POST /api/v1/projects/{key}/runs {name, branch?,
// tickets?}: the caller makes the run; the name is taken in any case.
func APIRunCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		var in struct {
			Name    string   `json:"name"`
			Branch  string   `json:"branch"`
			Tickets []string `json:"tickets"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		n := &names{ctx: r.Context(), d: d, p: p, fields: map[string]string{}}
		ids := ticketIDs(n, "tickets", in.Tickets)
		if n.fail(w, r) {
			return
		}
		run, err := d.Core.CreateRun(r.Context(), apiActor(r).ID, p.ID, core.RunInput{Name: in.Name, Branch: in.Branch, TicketIDs: ids})
		if err != nil {
			apiCoreFail(w, r, d, p, err)
			return
		}
		writeRun(w, r, d, p, run, http.StatusCreated, false)
	}
}

// APIRunUpdate is PATCH /api/v1/projects/{key}/runs/{name} {add?, remove?,
// branch?}: only what is sent changes.
func APIRunUpdate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, run, ok := apiRun(w, r, d)
		if !ok {
			return
		}
		var in struct {
			Add    []string `json:"add"`
			Remove []string `json:"remove"`
			Branch *string  `json:"branch"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		n := &names{ctx: r.Context(), d: d, p: p, fields: map[string]string{}}
		add := ticketIDs(n, "add", in.Add)
		remove := ticketIDs(n, "remove", in.Remove)
		if n.fail(w, r) {
			return
		}
		run, err := d.Core.UpdateRun(r.Context(), apiActor(r).ID, run.ID, core.RunPatch{Add: add, Remove: remove, Branch: in.Branch})
		if err != nil {
			apiCoreFail(w, r, d, p, err)
			return
		}
		writeRun(w, r, d, p, run, http.StatusOK, false)
	}
}

// APIRunDelete is DELETE /api/v1/projects/{key}/runs/{name}: an unmerged
// run with no open merge approval goes; its tickets stay.
func APIRunDelete(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, run, ok := apiRun(w, r, d)
		if !ok {
			return
		}
		if err := d.Core.RemoveRun(r.Context(), apiActor(r).ID, run.ID); err != nil {
			apiCoreFail(w, r, d, p, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
