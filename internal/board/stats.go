package board

import (
	"context"
	"time"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// ProjectStats is one project's line on the projects page: its ready, in
// review and open ticket counts, its open milestone (the earliest due,
// else the first open one by name; nil when none is open), when it last
// changed (its newest event; zero when it has none) and its project links
// (LoadProjectLinks' order; VAQ-119).
type ProjectStats struct {
	Ready, InReview, Open int
	Milestone             *MilestoneProgress
	LastChange            time.Time
	Links                 []ProjectLink
}

// LoadProjectStats reads every project's stats, by project id, in a fixed
// number of queries however many projects there are: one per stat across
// all projects, and one readiness batch for the board-ready tickets of
// projects with the workflow on, and one for every project link. Ready is the board's rule, and with the
// workflow on readiness's too, so it counts the cards the board and Focus
// mark ready.
func LoadProjectStats(ctx context.Context, q *gen.Queries, files readiness.Files) (map[string]ProjectStats, error) {
	rows, err := q.ListProjectStats(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ProjectStats, len(rows))
	for _, r := range rows {
		s := ProjectStats{InReview: int(r.InReview), Open: int(r.OpenCount)}
		if r.LastChange != "" {
			if at, err := timefmt.Parse(r.LastChange); err == nil {
				s.LastChange = at
			}
		}
		out[r.ProjectID] = s
	}
	ready, err := CountReady(ctx, q, files)
	if err != nil {
		return nil, err
	}
	for id, n := range ready {
		if s, ok := out[id]; ok {
			s.Ready = n
			out[id] = s
		}
	}
	ms, err := q.ListOpenMilestoneProgress(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		s, ok := out[m.ProjectID]
		if !ok || s.Milestone != nil {
			continue // the first in each project's order wins
		}
		mp := MilestoneProgress{ID: m.ID, Name: m.Name, Done: m.Done, Total: m.Total}
		if m.DueOn.Valid {
			mp.Due = timefmt.Day(m.DueOn.String)
		}
		s.Milestone = &mp
		out[m.ProjectID] = s
	}
	links, err := LoadProjectLinks(ctx, q)
	if err != nil {
		return nil, err
	}
	for id, ls := range links {
		if s, ok := out[id]; ok {
			s.Links = ls
			out[id] = s
		}
	}
	return out, nil
}

// CountReady is every project's ready count, by project id (projects with
// none are absent): the board's rule, and with the workflow on readiness's
// too, in a fixed number of queries. The projects page, Live, the board
// and Focus agree because they count through it.
func CountReady(ctx context.Context, q *gen.Queries, files readiness.Files) (map[string]int, error) {
	out := map[string]int{}
	ready, err := q.ListBoardReadyTickets(ctx)
	if err != nil {
		return nil, err
	}
	var gated []string // board-ready tickets of workflow projects
	project := map[string]string{}
	for _, r := range ready {
		if r.Workflow == 1 {
			gated = append(gated, r.ID)
			project[r.ID] = r.ProjectID
			continue
		}
		out[r.ProjectID]++
	}
	if len(gated) > 0 {
		got, err := readiness.CheckAll(ctx, q, files, gated)
		if err != nil {
			return nil, err
		}
		for _, id := range gated {
			if rd, ok := got[id]; ok && rd.Ready {
				out[project[id]]++
			}
		}
	}
	return out, nil
}
