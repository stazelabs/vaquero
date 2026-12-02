package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// cmdStopped prints where a project's work stopped (VAQ-346): what was in
// progress with its last entry and next line, what is next, what is
// unanswered or only assumed, and the branches not merged. It reads stored
// facts only, so it is right after a session died mid-task. Text from
// tickets, entries and questions is printed without control characters
// (terminalSafe).
func cmdStopped(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero stopped KEY")
	pos, err := c.parse(args, 1, 1)
	return c.connected(ctx, err, func() error {
		var st api.Stopped
		if err := c.call(ctx, "GET", "/api/v1/projects/"+url.PathEscape(strings.ToUpper(pos[0]))+"/stopped", nil, &st); err != nil {
			return err
		}
		c.emit(st, func() { _, _ = io.WriteString(c.stdout, terminalSafe(stoppedText(st))) })
		return nil
	})
}

// stoppedLabel is the width of stoppedText's first column.
const stoppedLabel = 14

// stoppedText is where it stopped in the page's shape:
//
//	Stopped Nov 18, 2026, mid-task.
//	In progress   VAQ-12 Import from CSV — "parser done" (claude, Nov 18, 2026)
//	              Next: "dedupe" (claude, Nov 18, 2026)
//	Next          VAQ-13 Export, then VAQ-9
//	Unanswered    1 question: "Keep SQLite or move to Postgres?"
//	Assumed       3 still unconfirmed
//	Unmerged      branch vaq-12, 4 commits past main
func stoppedText(st api.Stopped) string {
	var b strings.Builder
	switch {
	case st.LastEvent == "":
		b.WriteString("Nothing has happened in " + st.Project + " yet.\n")
	case st.Idle && len(st.InProgress) > 0:
		b.WriteString("Stopped " + instantDay(st.LastEvent) + ", mid-task.\n")
	case st.Idle:
		b.WriteString("Stopped " + instantDay(st.LastEvent) + ".\n")
	default:
		b.WriteString("Still active: the last change was " + instantDay(st.LastEvent) + ".\n")
	}
	row := func(label, text string) {
		fmt.Fprintf(&b, "%-*s%s\n", stoppedLabel, label, text)
	}
	by := func(l *api.LogLine) string { return " (" + l.By + ", " + instantDay(l.At) + ")" }
	if len(st.InProgress) == 0 {
		row("In progress", "Nothing")
	}
	for i, k := range st.InProgress {
		line := k.Key + " " + k.Title
		if k.Last != nil {
			line += " — “" + k.Last.Text + "”" + by(k.Last)
		}
		row(firstOnly(i, "In progress"), line)
		if k.NextLine != nil {
			row("", "Next: “"+k.NextLine.Text+"”"+by(k.NextLine))
		}
	}
	next := "Nothing ready"
	for i, k := range st.Next {
		switch i {
		case 0:
			next = k.Key + " " + k.Title
		case 1:
			next += ", then " + k.Key
		default:
			next += " and " + k.Key
		}
	}
	row("Next", next)
	switch {
	case st.Questions == 0:
		row("Unanswered", "None")
	case len(st.FirstQuestions) == 0:
		// The count and the list are two reads; one answered between them
		// leaves the list short.
		row("Unanswered", strconv.FormatInt(st.Questions, 10)+" open")
	case st.Questions == 1:
		row("Unanswered", "1 question: “"+st.FirstQuestions[0].Question+"”")
	default:
		row("Unanswered", strconv.FormatInt(st.Questions, 10)+" questions, the first: “"+st.FirstQuestions[0].Question+"”")
	}
	if st.Assumed == 0 {
		row("Assumed", "None")
	} else {
		row("Assumed", strconv.FormatInt(st.Assumed, 10)+" still unconfirmed")
	}
	for i, r := range st.Runs {
		row(firstOnly(i, "Unmerged"), stoppedRun(r))
	}
	if st.GitNote != "" {
		row(firstOnly(len(st.Runs), "Unmerged"), st.GitNote)
	}
	return b.String()
}

// firstOnly is label for a section's first row (i 0), "" for the rest.
func firstOnly(i int, label string) string {
	if i == 0 {
		return label
	}
	return ""
}

// stoppedRun is an unmerged run in one line, as the page has it
// (templates.StoppedRunLine).
func stoppedRun(r api.StoppedRun) string {
	s := "branch " + r.Branch
	if r.Name != r.Branch {
		s = r.Name + ", " + s
	}
	switch {
	case r.CommitsPastMain != nil && *r.CommitsPastMain == 1:
		s += ", 1 commit past main"
	case r.CommitsPastMain != nil:
		s += ", " + strconv.Itoa(*r.CommitsPastMain) + " commits past main"
	case r.Head != "":
		s += ", head " + r.Head[:min(len(r.Head), 7)] + " recorded " + instantDay(r.HeadAt)
	}
	if r.Problem != "" {
		s += " (" + r.Problem + ")"
	}
	return s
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
