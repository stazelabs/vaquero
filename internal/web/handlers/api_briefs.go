package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// badRevision is a 422 on revision with msg.
func badRevision(msg string) *api.Failure {
	f := api.Fail(http.StatusUnprocessableEntity, "invalid", msg)
	f.Fields = map[string]string{"revision": msg}
	return f
}

// APIBrief is GET /api/v1/projects/{key}/brief (VAQ-344): the current
// revision, or ?revision=N an earlier one (the current one included). A
// project without a brief is 404 "KEY has no brief."
func APIBrief(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		var n int64
		if s := r.URL.Query().Get("revision"); s != "" {
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil || v < 1 {
				api.WriteFailure(w, badRevision("Brief revisions are numbered from 1."))
				return
			}
			n = v
		}
		cur, err := d.R.GetProjectBrief(r.Context(), p.ID)
		if errors.Is(err, sql.ErrNoRows) {
			api.WriteFailure(w, api.NotFound(p.Key+" has no brief."))
			return
		}
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		if n == 0 || n == cur.Revision {
			api.WriteJSON(w, http.StatusOK, api.Brief{Project: p.Key, Revision: cur.Revision, Body: cur.Body, UpdatedBy: cur.UpdatedByName, UpdatedAt: cur.UpdatedAt})
			return
		}
		rev, err := d.R.GetBriefRevision(r.Context(), gen.GetBriefRevisionParams{BriefID: cur.ID, Revision: n})
		if errors.Is(err, sql.ErrNoRows) {
			api.WriteFailure(w, api.NotFound("The brief for "+p.Key+" has no revision "+strconv.FormatInt(n, 10)+"."))
			return
		}
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, api.Brief{Project: p.Key, Revision: rev.Revision, Body: rev.Body, UpdatedBy: rev.ActorName, UpdatedAt: rev.At})
	}
}

// APIBriefSave is PUT /api/v1/projects/{key}/brief: {"body", "revision"}.
// Without a revision it writes the project's first brief; with one, that
// revision must be the current one. A stale save is 409 with the brief as
// it is now.
func APIBriefSave(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		var in struct {
			Body     string `json:"body"`
			Revision *int64 `json:"revision"` // nil: a first brief; 0 is refused
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		var base int64
		if in.Revision != nil {
			if base = *in.Revision; base < 1 {
				api.WriteFailure(w, badRevision("Send the revision you read, 1 or more, or leave it out to write a new brief."))
				return
			}
		}
		saved, err := d.Core.SaveBrief(r.Context(), apiActor(r).ID, p.ID, in.Body, base)
		if err != nil {
			f := api.FromCore(err, nil)
			if bc, ok := errors.AsType[*core.BriefConflict](err); ok {
				f.Current = briefDTO(r, d, p, bc.Current)
			}
			apiFail(w, r, d, f, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, briefDTO(r, d, p, saved))
	}
}

// briefDTO is b as the API answers it; its author is named, or left empty
// when the name can't be read.
func briefDTO(r *http.Request, d Deps, p gen.Project, b gen.Brief) api.Brief {
	out := api.Brief{Project: p.Key, Revision: b.Revision, Body: b.Body, UpdatedAt: b.UpdatedAt}
	if a, err := d.R.GetActor(r.Context(), b.UpdatedBy); err == nil {
		out.UpdatedBy = core.ActorName(a)
	}
	return out
}
