package board

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// Where it stopped (VAQ-346): how long a project goes without an event
// before Focus shows it, how many ready tickets and open questions it
// names, and how long a line it quotes.
const (
	IdleAfter        = 3 * 24 * time.Hour
	StoppedNext      = 3
	StoppedQuestions = 3
	StoppedLine      = 120
)

// Stopped is where a project's work stopped: what was in progress with
// its last work log entry and its next line, the next ready tickets, what
// is unanswered, what is still only assumed, and the runs not merged. It
// is read from stored facts alone (tickets, the work log, decisions, runs
// and the project's events, and git when there is a clone), never from
// sessions, so it is right after a session died mid-task.
type Stopped struct {
	Project gen.Project
	// At is when it was read. LastEventAt is the project's newest event,
	// as stored ("" for none); Idle says none came within IdleAfter.
	At          time.Time
	LastEventAt string
	Idle        bool
	// InProgress is the tickets in an in progress status, in board order.
	InProgress []StoppedTicket
	// Next is the first StoppedNext ready tickets, in the ready queue's
	// order (priority, then board order).
	Next []StoppedTicket
	// Questions counts the open questions, assumptions left out;
	// FirstQuestions is the oldest StoppedQuestions of them.
	Questions      int64
	FirstQuestions []StoppedQuestion
	// Assumed counts the assumptions nobody has confirmed or changed.
	Assumed int64
	// Runs is the unmerged runs, oldest first.
	Runs []StoppedRun
	// GitNote says why the runs carry no commit counts when git was
	// wanted and couldn't be read: "The repository is busy." and the like.
	// The caller sets it; "" otherwise.
	GitNote string
}

// StoppedTicket is a ticket where it stopped: its key and title, and for
// one in progress its newest ordinary work log entry (Last) and its
// newest next line (NextLine), each nil for none.
type StoppedTicket struct {
	Key, Title     string
	Last, NextLine *LogLine
}

// LogLine is a work log entry in one line: its first line (FirstLine, cut
// to StoppedLine), who wrote it and when, as stored.
type LogLine struct {
	Text, By, At string
}

// StoppedQuestion is an open question: its id and first line.
type StoppedQuestion struct {
	ID, Text string
}

// StoppedRun is an unmerged run: its name and branch; Ahead, its commits
// past main as git counted them at ReadAt (AheadKnown false when git
// wasn't read, Problem saying why when it was and failed); and Head, the
// last branch head Vaquero recorded (a merge approval's pin), at HeadAt
// ("" for none).
type StoppedRun struct {
	Name, Branch string
	Ahead        int
	AheadKnown   bool
	ReadAt       string
	Problem      string
	Head, HeadAt string
}

// Branches counts a branch's commits past main: a *gitread.Repo.
type Branches interface {
	CommitsPastMain(ctx context.Context, branch string) (int, error)
}

// LastEvent is when p's newest event happened (as stored, "" for none)
// and whether p is idle at now: an event exists and none came within
// IdleAfter. A project with no events at all isn't idle: nothing stopped.
func LastEvent(ctx context.Context, q *gen.Queries, p gen.Project, now time.Time) (at string, idle bool, err error) {
	at, err = q.ProjectLastEventAt(ctx, sql.NullString{String: p.ID, Valid: true})
	if err != nil || at == "" {
		return at, false, err
	}
	t, err := timefmt.Parse(at)
	if err != nil {
		return at, false, err
	}
	return at, now.Sub(t) >= IdleAfter, nil
}

// LoadStopped reads where p stopped as of now, in a fixed number of
// queries however many tickets, entries, decisions or runs: the board's
// columns (statuses, tickets, tags, and with the workflow on one
// readiness batch), the in-progress tickets' newest entries, the
// decisions' counts and first questions, the unmerged runs and the last
// event. With git (nil for none), one rev-list per unmerged run counts
// its commits past main.
func LoadStopped(ctx context.Context, q *gen.Queries, files readiness.Files, p gen.Project, owner gen.Actor, now time.Time, git Branches) (Stopped, error) {
	st := Stopped{Project: p, At: now}
	var err error
	if st.LastEventAt, st.Idle, err = LastEvent(ctx, q, p, now); err != nil {
		return st, err
	}
	cols, _, err := columns(ctx, q, files, p, owner, Filter{Priority: -1}, time.Time{})
	if err != nil {
		return st, err
	}
	var ready []Card
	var ids []string
	for _, c := range cols {
		for _, k := range c.Cards {
			switch {
			case c.Status.Category == "in_progress":
				st.InProgress = append(st.InProgress, StoppedTicket{Key: k.Key, Title: k.Title})
				ids = append(ids, k.ID)
			case k.Ready:
				ready = append(ready, k)
			}
		}
	}
	slices.SortStableFunc(ready, func(a, b Card) int { return priorityRank(a.Priority) - priorityRank(b.Priority) })
	for _, k := range ready[:min(len(ready), StoppedNext)] {
		st.Next = append(st.Next, StoppedTicket{Key: k.Key, Title: k.Title})
	}
	if len(ids) > 0 {
		rows, err := q.ListLatestWorkLog(ctx, ids)
		if err != nil {
			return st, err
		}
		at := map[string]int{}
		for i, id := range ids {
			at[id] = i
		}
		for _, r := range rows {
			i, ok := at[r.TicketID]
			if !ok {
				continue
			}
			l := &LogLine{Text: FirstLine(r.Body, StoppedLine), By: core.ActorName(gen.Actor{Name: r.AuthorName, DisplayName: r.AuthorDisplayName}), At: r.At}
			if r.Kind == core.WorkLogNext {
				st.InProgress[i].NextLine = l
			} else {
				st.InProgress[i].Last = l
			}
		}
	}
	counts, err := q.CountStoppedDecisions(ctx, p.ID)
	if err != nil {
		return st, err
	}
	st.Questions, st.Assumed = counts.Questions, counts.Assumed
	if st.Questions > 0 {
		qs, err := q.ListStoppedQuestions(ctx, gen.ListStoppedQuestionsParams{ProjectID: p.ID, Max: StoppedQuestions})
		if err != nil {
			return st, err
		}
		for _, d := range qs {
			st.FirstQuestions = append(st.FirstQuestions, StoppedQuestion{ID: d.ID, Text: FirstLine(d.Question, StoppedLine)})
		}
	}
	runs, err := q.ListStoppedRuns(ctx, p.ID)
	if err != nil {
		return st, err
	}
	for _, r := range runs {
		sr := StoppedRun{Name: r.Name, Branch: r.Branch, Head: r.Head, HeadAt: r.HeadAt}
		if git != nil {
			n, err := git.CommitsPastMain(ctx, r.Branch)
			switch {
			case err == nil:
				sr.Ahead, sr.AheadKnown, sr.ReadAt = n, true, timefmt.Format(now)
			case errors.Is(err, gitread.ErrNoRev):
				sr.Problem = "The branch isn't in the repository."
			case ctx.Err() != nil:
				return st, ctx.Err()
			default:
				sr.Problem = "Can't read the branch."
			}
		}
		st.Runs = append(st.Runs, sr)
	}
	return st, nil
}
