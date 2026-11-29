package handlers

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

const (
	defaultAuditHistory = 20
	maxAuditHistory     = 100
)

// auditRow is an audit with its recorder's names, as the list queries read it.
type auditRow struct {
	gen.Audit
	by string
}

func shownName(name, display string) string {
	if display != "" {
		return display
	}
	return name
}

// auditDTOs answers rows under their project's key, each with the keys now
// of the tickets it filed, read in one query for all of them.
func auditDTOs(r *http.Request, d Deps, p gen.Project, rows []auditRow) ([]api.Audit, error) {
	out := make([]api.Audit, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]string, len(rows))
	at := map[string]int{}
	for i, a := range rows {
		ids[i] = a.ID
		at[a.ID] = i
		out[i] = api.Audit{ID: a.ID, Project: p.Key, Kind: a.Kind, At: a.At, By: a.by, Commit: a.CommitSha, Note: a.Note, Tickets: []string{}}
	}
	keys, err := d.R.ListAuditTicketKeys(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		i := at[k.AuditID]
		out[i].Tickets = append(out[i].Tickets, core.TicketKey{Project: k.ProjectKey, Number: k.Number}.String())
	}
	return out, nil
}

// APIAudits is GET /api/v1/projects/{key}/audits[?kind=K&limit=N]: the four
// kinds in order, each with its latest record, whole UTC days since it and
// the runs merged since; a kind adds its history, newest first. Three reads
// plus a count per kind that has a record (VAQ-105, AC-R5).
func APIAudits(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		q := r.URL.Query()
		kind := strings.ToLower(strings.TrimSpace(q.Get("kind")))
		limit := int64(defaultAuditHistory)
		fields := map[string]string{}
		if kind != "" && !slices.Contains(core.AuditKinds, kind) {
			fields["kind"] = "Choose an audit kind: qa, hygiene, continuity or docs."
		}
		if q.Has("limit") {
			n, err := strconv.ParseInt(q.Get("limit"), 10, 64)
			if err != nil || n < 1 || n > maxAuditHistory {
				fields["limit"] = "limit is a number from 1 to 100."
			} else {
				limit = n
			}
		}
		if len(fields) > 0 {
			f := api.Fail(http.StatusUnprocessableEntity, "invalid", "Some filters can't be used.")
			if len(fields) == 1 {
				for _, m := range fields {
					f.Message = m
				}
			}
			f.Fields = fields
			api.WriteFailure(w, f)
			return
		}
		ctx := r.Context()
		latest, err := d.R.ListLatestAudits(ctx, p.ID)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		var rows []auditRow
		for _, a := range latest {
			rows = append(rows, auditRow{gen.Audit{ID: a.ID, ProjectID: a.ProjectID, Kind: a.Kind, At: a.At, ActorID: a.ActorID, CommitSha: a.CommitSha, Note: a.Note}, shownName(a.ActorName, a.ActorDisplayName)})
		}
		nLatest := len(rows)
		if kind != "" {
			hist, err := d.R.ListAuditHistory(ctx, gen.ListAuditHistoryParams{ProjectID: p.ID, Kind: kind, Max: limit})
			if err != nil {
				apiFail(w, r, d, api.Internal(), err)
				return
			}
			for _, a := range hist {
				rows = append(rows, auditRow{gen.Audit{ID: a.ID, ProjectID: a.ProjectID, Kind: a.Kind, At: a.At, ActorID: a.ActorID, CommitSha: a.CommitSha, Note: a.Note}, shownName(a.ActorName, a.ActorDisplayName)})
			}
		}
		dtos, err := auditDTOs(r, d, p, rows)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		out := api.Audits{Kinds: make([]api.AuditKind, 0, len(core.AuditKinds))}
		for _, k := range core.AuditKinds {
			ak := api.AuditKind{Kind: k}
			for i := range nLatest {
				if dtos[i].Kind != k {
					continue
				}
				a := dtos[i]
				ak.Last = &a
				at, perr := timefmt.Parse(a.At)
				if perr != nil {
					apiFail(w, r, d, api.Internal(), perr)
					return
				}
				days := int(startOfDay(d.Now()).Sub(startOfDay(at)) / (24 * time.Hour))
				n, cerr := d.R.CountRunMergesSince(ctx, gen.CountRunMergesSinceParams{ProjectID: sql.NullString{String: p.ID, Valid: true}, At: a.At})
				if cerr != nil {
					apiFail(w, r, d, api.Internal(), cerr)
					return
				}
				merged := int(n)
				ak.DaysSince, ak.RunsMergedSince = &days, &merged
			}
			out.Kinds = append(out.Kinds, ak)
		}
		if kind != "" {
			out.History = dtos[nLatest:]
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}

// startOfDay is t's UTC date at midnight.
func startOfDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// APIAuditCreate is POST /api/v1/projects/{key}/audits {kind, commit?,
// note?, tickets?}: the caller records that an audit ran; any actor may.
func APIAuditCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		var in struct {
			Kind    string   `json:"kind"`
			Commit  string   `json:"commit"`
			Note    string   `json:"note"`
			Tickets []string `json:"tickets"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		a := apiActor(r)
		rec, err := d.Core.RecordAudit(r.Context(), a.ID, p.ID, core.AuditInput{Kind: in.Kind, Commit: in.Commit, Note: in.Note, Tickets: in.Tickets})
		if err != nil {
			apiCoreFail(w, r, d, p, err)
			return
		}
		out, err := auditDTOs(r, d, p, []auditRow{{rec, core.ActorName(a)}})
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusCreated, out[0])
	}
}
