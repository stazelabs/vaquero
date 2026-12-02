package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/runs"
	"github.com/stazelabs/vaquero/internal/units"
)

// cmdDecisions lists decisions, newest first.
func cmdDecisions(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero decisions [KEY] [--state open|answered|withdrawn] [--kind question|ruling|approval] [--ticket T] [--run NAME] [--limit N]")
	state := c.fs.String("state", "", "open, answered or withdrawn")
	kind := c.fs.String("kind", "", "question, ruling or approval")
	ticket := c.fs.String("ticket", "", "only decisions about this ticket")
	run := c.fs.String("run", "", "only decisions naming this run (needs KEY)")
	limit := c.fs.Int("limit", 100, "at most this many")
	pos, err := c.parse(args, 0, 1)
	return c.connected(ctx, err, func() error {
		q := url.Values{"limit": {strconv.Itoa(*limit)}}
		if len(pos) == 1 {
			q.Set("project", pos[0])
		}
		for k, v := range map[string]string{"state": *state, "kind": *kind, "ticket": *ticket, "run": *run} {
			if v != "" {
				q.Set(k, v)
			}
		}
		var ds []api.Decision
		if err := c.call(ctx, "GET", "/api/v1/decisions?"+q.Encode(), nil, &ds); err != nil {
			return err
		}
		c.emit(ds, func() {
			rows := [][]string{{"ID", "KIND", "STATE", "TICKETS", "QUESTION", "ANSWER"}}
			for _, d := range ds {
				rows = append(rows, []string{d.ID, kindWords(d), d.State, strings.Join(d.Tickets, ","), units.Clip(d.Question, 60), units.Clip(d.Answer, 40)})
			}
			c.table(rows)
		})
		return nil
	})
}

// cmdDecision shows, asks, rules on, answers and withdraws decisions. Only
// the owner answers: without --agent the answer is the owner's own
// (direct); with --agent it is relayed by that agent and needs --words,
// the owner's answer quoted.
func cmdDecision(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero decision show ID | ask KEY QUESTION [--ticket T]... [--option \"LABEL: TRADE-OFF\"]... [--approval plan|merge|release] [--recommend LABEL] [--recommend-why TEXT] [--why TEXT] [--run R]... [--tag VERSION] [--assumed [--source WHERE]]" +
		" | rule KEY QUESTION ANSWER [same flags] [--note TEXT] [--found SOURCE] | answer ID [OPTION] [--text TEXT] [--note TEXT] [--words TEXT] [--move-on | --hold] | go ID [--words TEXT] | withdraw ID"
	c := newCmd(stdout, stderr, usage)
	var tickets, options stringList
	c.fs.Var(&tickets, "ticket", "a ticket it concerns (repeatable)")
	c.fs.Var(&options, "option", "an option, LABEL or LABEL: TRADE-OFF (repeatable)")
	approval := c.fs.String("approval", "", "ask for an approval of a plan, merge or release")
	recommend := c.fs.String("recommend", "", "the label of the option you recommend")
	recommendWhy := c.fs.String("recommend-why", "", "why you recommend it")
	why := c.fs.String("why", "", "why it matters")
	var runNames stringList
	c.fs.Var(&runNames, "run", "a run it belongs to (repeat for a release approval's runs)")
	tag := c.fs.String("tag", "", "a release approval's version tag, such as v0.1.11")
	note := c.fs.String("note", "", "a note on the answer")
	text := c.fs.String("text", "", "an answer in words, instead of an option")
	words := c.fs.String("words", "", "the owner's words, quoted, when an agent relays them")
	moveOn := c.fs.Bool("move-on", false, "an answer with a step: take it now")
	hold := c.fs.Bool("hold", false, "an answer with a step: record it and wait for go")
	assumed := c.fs.Bool("assumed", false, "ask: record an assumption, for the owner to confirm or change")
	source := c.fs.String("source", "", "ask --assumed: where the assumption was written")
	found := c.fs.String("found", "", "rule: record a decision found elsewhere, naming the document, ticket or commit")
	pos, err := c.parse(args, 2, 4)
	if err != nil {
		return c.finish(err)
	}
	askFlags := []string{"ticket", "option", "recommend", "recommend-why", "why", "run", "tag"}
	verb := pos[0]
	shape := map[string]struct {
		min, max int
		flags    []string
	}{
		"show":     {2, 2, nil},
		"withdraw": {2, 2, nil},
		"ask":      {3, 3, append([]string{"approval", "assumed", "source"}, askFlags...)},
		// A ruling records its answer: no --recommend (ruling T-R4).
		"rule":   {4, 4, append([]string{"note", "found"}, slices.DeleteFunc(slices.Clone(askFlags), func(f string) bool { return f == "recommend" })...)},
		"answer": {2, 3, []string{"text", "note", "words", "move-on", "hold"}},
		"go":     {2, 2, []string{"words"}},
	}
	s, ok := shape[verb]
	if !ok || len(pos) < s.min || len(pos) > s.max {
		return c.finish(usageError{usage: usage})
	}
	if err := c.only(verb, s.flags...); err != nil {
		return c.finish(err)
	}
	if verb == "ask" && c.set("source") && !*assumed {
		return c.finish(usageError{usage: usage, hint: "--source goes with --assumed"})
	}
	if verb == "answer" && (len(pos) == 3) == (*text != "") {
		return c.finish(usageError{usage: usage, hint: "answer takes an OPTION or --text, one of them"})
	}
	return c.connected(ctx, nil, func() error {
		var d api.Decision
		switch verb {
		case "show":
			if err := c.call(ctx, "GET", "/api/v1/decisions/"+url.PathEscape(pos[1]), nil, &d); err != nil {
				return err
			}
			c.emit(d, func() { printDecision(c.stdout, d, strings.TrimRight(c.client.BaseURL, "/")) })
		case "withdraw":
			if err := c.call(ctx, "POST", "/api/v1/decisions/"+url.PathEscape(pos[1])+"/withdraw", nil, &d); err != nil {
				return err
			}
			c.emit(d, func() { fmt.Fprintf(c.stdout, "Withdrew %s.\n", d.ID) })
		case "ask", "rule":
			b := map[string]any{"project": pos[1], "question": pos[2], "kind": "question"}
			if *approval != "" {
				b["kind"], b["subject"] = "approval", *approval
			}
			if len(tickets) > 0 {
				b["tickets"] = []string(tickets)
			}
			opts := make([]api.DecisionOption, 0, len(options))
			for _, o := range options {
				label, trade, _ := strings.Cut(o, ":")
				opts = append(opts, api.DecisionOption{Label: strings.TrimSpace(label), Tradeoff: strings.TrimSpace(trade)})
			}
			if len(opts) > 0 {
				b["options"] = opts
			}
			for k, v := range map[string]string{"recommended": *recommend, "recommendation": *recommendWhy, "why": *why, "tag": *tag} {
				if v != "" {
					b[k] = v
				}
			}
			// A release approval names its runs; anything else one run
			// (a second is core's refusal to word).
			switch {
			case len(runNames) == 0:
			case len(runNames) == 1 && *approval != "release":
				b["run"] = runNames[0]
			default:
				b["runs"] = []string(runNames)
			}
			if *assumed {
				b["basis"] = "assumed"
				if *source != "" {
					b["source"] = *source
				}
			}
			if c.set("found") {
				b["basis"], b["source"] = "found", *found
			}
			if verb == "rule" {
				b["kind"] = "ruling"
				a := map[string]string{"text": pos[3]}
				for _, o := range opts {
					if strings.EqualFold(o.Label, strings.TrimSpace(pos[3])) {
						a = map[string]string{"option": o.Label}
					}
				}
				if *note != "" {
					a["note"] = *note
				}
				b["answer"] = a
			}
			if err := c.call(ctx, "POST", "/api/v1/decisions", b, &d); err != nil {
				return err
			}
			c.emit(d, func() { fmt.Fprintln(c.stdout, d.ID) })
		case "go":
			b := map[string]string{}
			if *words != "" {
				b["words"] = *words
			}
			if err := c.call(ctx, "POST", "/api/v1/decisions/"+url.PathEscape(pos[1])+"/go", b, &d); err != nil {
				return err
			}
			c.emit(d, func() { fmt.Fprintf(c.stdout, "Resumed %s.\n", d.ID) })
		case "answer":
			// Where the pair, move on or hold, applies, the owner says
			// which; where it doesn't, neither flag is taken.
			var cur api.Decision
			if err := c.call(ctx, "GET", "/api/v1/decisions/"+url.PathEscape(pos[1]), nil, &cur); err != nil {
				return err
			}
			applies := cur.Step != nil && cur.Step.Applies
			if applies && cur.Kind == "approval" {
				applies = len(pos) == 3 && strings.EqualFold(strings.TrimSpace(pos[2]), cur.Approves)
			}
			switch {
			case applies && *moveOn == *hold:
				return usageError{usage: usage, hint: "Say --move-on or --hold."}
			case !applies && (*moveOn || *hold):
				return usageError{usage: usage, hint: "That answer has nothing to move on; leave out --move-on and --hold."}
			}
			b := map[string]any{}
			if len(pos) == 3 {
				b["option"] = pos[2]
			}
			for k, v := range map[string]string{"text": *text, "note": *note, "words": *words} {
				if v != "" {
					b[k] = v
				}
			}
			if applies {
				b["move_on"] = *moveOn
			}
			if err := c.call(ctx, "POST", "/api/v1/decisions/"+url.PathEscape(pos[1])+"/answer", b, &d); err != nil {
				return err
			}
			c.emit(d, func() {
				if d.Answered == "relayed" {
					fmt.Fprintf(c.stdout, "Relayed the owner's answer to %s: %s.\n", d.ID, strings.TrimRight(d.Answer, "."))
				} else {
					fmt.Fprintf(c.stdout, "Answered %s: %s.\n", d.ID, strings.TrimRight(d.Answer, "."))
				}
				if d.Held {
					fmt.Fprintf(c.stdout, "On hold: Go with vaquero decision go %s\n", d.ID)
				}
			})
		}
		return nil
	})
}

// kindWords is a decision's kind, with an approval's subject.
func kindWords(d api.Decision) string {
	if d.Subject != "" {
		return d.Kind + " (" + d.Subject + ")"
	}
	return d.Kind
}

// printDecision writes a decision for people: what was asked, the
// options, the answer with who gave it and how, and, while it waits, where
// to answer it in the web (the inbox, through /decisions/{id}).
func printDecision(w io.Writer, d api.Decision, server string) {
	state := strings.ToUpper(d.State[:1]) + d.State[1:]
	fmt.Fprintf(w, "%s · %s · %s · %s\n", d.ID, strings.ToUpper(kindWords(d)[:1])+kindWords(d)[1:], state, d.Project)
	if len(d.Tickets) > 0 {
		fmt.Fprintf(w, "Tickets: %s\n", strings.Join(d.Tickets, ", "))
	}
	fmt.Fprintf(w, "Asked by %s · %s\n", d.AskedBy, d.AskedAt)
	switch {
	case d.Basis == "assumed" && d.Source != "":
		fmt.Fprintf(w, "Assumed, written in %s\n", d.Source)
	case d.Basis == "assumed":
		fmt.Fprintln(w, "Assumed")
	case d.Basis == "found":
		fmt.Fprintf(w, "Found in %s\n", d.Source)
	}
	fmt.Fprintf(w, "\n%s\n", d.Question)
	if len(d.Options) > 0 {
		fmt.Fprintln(w, "\nOptions:")
		for _, o := range d.Options {
			if o.Tradeoff != "" {
				fmt.Fprintf(w, "  - %s: %s\n", o.Label, o.Tradeoff)
			} else {
				fmt.Fprintf(w, "  - %s\n", o.Label)
			}
		}
	}
	if len(d.Asked) > 0 {
		// What an Approve covers, as asked.
		fmt.Fprintln(w, "\nApproving covers:")
		for _, a := range d.Asked {
			line := fmt.Sprintf("  %s at plan revision %d", a.Ticket, a.PlanRevision)
			if a.Parent != "" {
				line += ", under " + a.Parent
			}
			fmt.Fprintln(w, line)
			for _, c := range a.Children {
				fmt.Fprintf(w, "    %s  %s\n", c.Key, c.Title)
			}
		}
	}
	if d.Run != "" && d.Head != "" {
		fmt.Fprintf(w, "\nRun: %s at %s\n", d.Run, runs.Short(d.Head))
	} else if d.Run != "" {
		fmt.Fprintf(w, "\nRun: %s\n", d.Run)
	}
	if d.Tag != "" {
		fmt.Fprintf(w, "Release: %s covers %s\n", d.Tag, strings.Join(d.Runs, ", "))
	}
	if d.Recommended != "" {
		fmt.Fprintf(w, "\nRecommended: %s\n", d.Recommended)
		if d.Recommendation != "" {
			fmt.Fprintf(w, "Why: %s\n", d.Recommendation)
		}
	} else if d.Recommendation != "" {
		fmt.Fprintf(w, "\nRecommendation: %s\n", d.Recommendation)
	}
	if d.Why != "" {
		fmt.Fprintf(w, "Why it matters: %s\n", d.Why)
	}
	if d.State == "answered" {
		how := ""
		switch d.Answered {
		case "direct":
			how = ", directly"
		case "relayed":
			how = ", relayed by " + d.RelayedBy
		}
		fmt.Fprintf(w, "\nAnswer: %s (%s%s · %s)\n", d.Answer, d.AnsweredBy, how, d.AnsweredAt)
		if d.Note != "" {
			fmt.Fprintf(w, "Note: %s\n", d.Note)
		}
		if d.Words != "" {
			fmt.Fprintf(w, "The owner's words: %s\n", d.Words)
		}
	}
	for _, a := range d.Approvals {
		fmt.Fprintf(w, "Approved %s at plan revision %d\n", a.Ticket, a.PlanRevision)
	}
	if d.Held {
		fmt.Fprintf(w, "\nOn hold: Go with vaquero decision go %s\n", d.ID)
	}
	// An open question or approval: where the owner answers it (VAQ-172).
	if d.State == "open" && d.Kind != "ruling" {
		fmt.Fprintf(w, "\nAnswer in the web: %s/decisions/%s\n", server, d.ID)
	}
}
