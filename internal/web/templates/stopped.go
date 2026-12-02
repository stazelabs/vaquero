package templates

import (
	"strconv"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// stoppedHeading is where it stopped's first line (VAQ-346): "Stopped Nov
// 18, 2026, mid-task." while a ticket is in progress, else "Stopped Nov
// 18, 2026."
func stoppedHeading(st board.Stopped) string {
	h := "Stopped " + instantDay(st.LastEventAt)
	if len(st.InProgress) > 0 {
		return h + ", mid-task."
	}
	return h + "."
}

// stoppedBy is an entry's author and day, "(claude, Nov 18, 2026)".
func stoppedBy(l *board.LogLine) string {
	return "(" + l.By + ", " + instantDay(l.At) + ")"
}

// stoppedQuestions is the Unanswered row: "1 question:", "3 questions,
// the first:" or "None".
func stoppedQuestions(st board.Stopped) string {
	switch st.Questions {
	case 0:
		return "None"
	case 1:
		return "1 question:"
	}
	return strconv.FormatInt(st.Questions, 10) + " questions, the first:"
}

// stoppedAssumed is the Assumed row: "3 still unconfirmed" or "None".
func stoppedAssumed(st board.Stopped) string {
	if st.Assumed == 0 {
		return "None"
	}
	return strconv.FormatInt(st.Assumed, 10) + " still unconfirmed"
}

// StoppedRunLine is an unmerged run in one line: "branch run-g, 4 commits
// past main" (counted from the server's clone), "branch run-g, head
// 1a2b3c4 recorded Nov 18, 2026" (the last head Vaquero recorded), or
// "branch run-g" (neither), with the run's name first when it isn't the
// branch's and git's problem after.
func StoppedRunLine(r board.StoppedRun) string {
	s := "branch " + r.Branch
	if r.Name != r.Branch {
		s = r.Name + ", " + s
	}
	switch {
	case r.AheadKnown && r.Ahead == 1:
		s += ", 1 commit past main"
	case r.AheadKnown:
		s += ", " + strconv.Itoa(r.Ahead) + " commits past main"
	case r.Head != "":
		s += ", head " + shortHash(r.Head) + " recorded " + instantDay(r.HeadAt)
	}
	if r.Problem != "" {
		s += " (" + r.Problem + ")"
	}
	return s
}

// shortHash is a commit's first seven characters.
func shortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// instantDay is a stored instant's UTC date, "Nov 18, 2026" (the stored
// text when it isn't one).
func instantDay(stamp string) string {
	t, err := timefmt.Parse(stamp)
	if err != nil {
		return stamp
	}
	return timefmt.DisplayDate(t, nil)
}
