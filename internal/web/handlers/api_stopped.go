package handlers

import (
	"context"
	"net/http"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// gitBusyStopped is where it stopped's note when no git batch is free.
const gitBusyStopped = "The repository is busy, so the commit counts are left out. Ask again in a couple of seconds."

// loadStopped reads where p stopped (VAQ-346). When p has unmerged runs
// and the server has a clone of p's repository, it counts each run's
// commits past main under a batch of the GitGate; a busy gate or an
// unreadable repository leaves the counts out and says so in GitNote. A
// project without a repository, or a server without git, has no counts and
// no note: the runs show the head Vaquero last recorded.
func loadStopped(ctx context.Context, d Deps, p gen.Project, owner gen.Actor) (board.Stopped, error) {
	now := d.Now()
	var git board.Branches
	note := ""
	if p.RepoPath != "" && gitMissing(d) == "" {
		runs, err := d.R.ListStoppedRuns(ctx, p.ID)
		if err != nil {
			return board.Stopped{}, err
		}
		if len(runs) > 0 {
			release, ok := d.GitGate.try()
			if !ok {
				note = gitBusyStopped
			} else {
				defer release()
				repo, f := openRepo(ctx, d, p)
				switch {
				case f == nil:
					git = repo
				case f.Code != "no_git":
					note = f.Message
				}
			}
		}
	}
	st, err := board.LoadStopped(ctx, d.R, d.files(), p, owner, now, git)
	st.GitNote = note
	return st, err
}

// stoppedDTO is where it stopped as the API answers it.
func stoppedDTO(st board.Stopped) api.Stopped {
	out := api.Stopped{
		Project: st.Project.Key, At: timefmt.Format(st.At), LastEvent: st.LastEventAt, Idle: st.Idle,
		InProgress: []api.StoppedTicket{}, Next: []api.StoppedTicket{}, Questions: st.Questions,
		FirstQuestions: []api.StoppedQuestion{}, Assumed: st.Assumed, Runs: []api.StoppedRun{}, GitNote: st.GitNote,
	}
	line := func(l *board.LogLine) *api.LogLine {
		if l == nil {
			return nil
		}
		return &api.LogLine{Text: l.Text, By: l.By, At: l.At}
	}
	for _, k := range st.InProgress {
		out.InProgress = append(out.InProgress, api.StoppedTicket{Key: k.Key, Title: k.Title, Last: line(k.Last), NextLine: line(k.NextLine)})
	}
	for _, k := range st.Next {
		out.Next = append(out.Next, api.StoppedTicket{Key: k.Key, Title: k.Title})
	}
	for _, q := range st.FirstQuestions {
		out.FirstQuestions = append(out.FirstQuestions, api.StoppedQuestion{ID: q.ID, Question: q.Text})
	}
	for _, r := range st.Runs {
		sr := api.StoppedRun{Name: r.Name, Branch: r.Branch, Problem: r.Problem, Head: r.Head, HeadAt: r.HeadAt}
		if r.AheadKnown {
			n := r.Ahead
			sr.CommitsPastMain, sr.CountedAt = &n, r.ReadAt
		}
		out.Runs = append(out.Runs, sr)
	}
	return out
}

// APIStopped is GET /api/v1/projects/{key}/stopped: where the project's
// work stopped (VAQ-346).
func APIStopped(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		st, err := loadStopped(r.Context(), d, p, apiActor(r))
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, stoppedDTO(st))
	}
}
