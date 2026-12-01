package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
)

func init() {
	cliCommands["criteria"] = cmdCriteria
	cliCommands["criterion"] = cmdCriterion
}

// cmdCriteria lists a ticket's acceptance criteria with their evidence,
// each piece checked against main (VAQ-331).
func cmdCriteria(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero criteria TICKET")
	pos, err := c.parse(args, 1, 1)
	return c.connected(ctx, err, func() error {
		key, err := canon(pos[0])
		if err != nil {
			return err
		}
		var cs []api.Criterion
		if err := c.call(ctx, "GET", "/api/v1/tickets/"+key+"/criteria", nil, &cs); err != nil {
			return err
		}
		c.emit(cs, func() {
			if len(cs) == 0 {
				fmt.Fprintf(c.stdout, "%s has no acceptance criteria.\n", key)
				return
			}
			for _, cr := range cs {
				text, _, _ := strings.Cut(cr.Text, "\n")
				fmt.Fprintf(c.stdout, "%s  %s  %s\n", cr.Key, cr.State, text)
				for _, ev := range cr.Evidence {
					line := "    " + ev.Kind + " " + ev.Target
					if !ev.Checked {
						line += " (" + ev.Check + ")"
					}
					fmt.Fprintln(c.stdout, line)
				}
			}
		})
		return nil
	})
}

// cmdCriterion marks a criterion met with evidence, reopens it or waives
// it (the owner only, with a note).
func cmdCriterion(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero criterion met TICKET AC-N --test PATH:NAME|--commit SHA|--review DECISION|--note TEXT ... | reopen TICKET AC-N [--note TEXT] | waive TICKET AC-N --note TEXT"
	c := newCmd(stdout, stderr, usage)
	var tests, commits, reviews, notes stringList
	c.fs.Var(&tests, "test", "met: a test as path:Name (repeatable)")
	c.fs.Var(&commits, "commit", "met: a commit (repeatable)")
	c.fs.Var(&reviews, "review", "met: a decision's id (repeatable)")
	c.fs.Var(&notes, "note", "a note: evidence for met (repeatable), why for reopen and waive")
	pos, err := c.parse(args, 3, 3)
	if err != nil {
		return c.finish(err)
	}
	state := map[string]string{"met": "met", "reopen": "open", "waive": "waived"}[pos[0]]
	if state == "" {
		return c.finish(usageError{usage: usage})
	}
	body := map[string]any{"state": state}
	switch pos[0] {
	case "met":
		var ev []map[string]string
		for _, list := range []struct {
			kind   string
			values stringList
		}{{"test", tests}, {"commit", commits}, {"review", reviews}, {"note", notes}} {
			for _, v := range list.values {
				ev = append(ev, map[string]string{"kind": list.kind, "target": v})
			}
		}
		if len(ev) > 0 {
			body["evidence"] = ev
		}
	case "reopen", "waive":
		if err := c.only(pos[0], "note"); err != nil {
			return c.finish(err)
		}
		if len(notes) > 1 {
			return c.finish(usageError{usage: usage, hint: pos[0] + " takes one --note"})
		}
		if len(notes) == 1 {
			body["note"] = notes[0]
		}
	}
	return c.connected(ctx, nil, func() error {
		key, err := canon(pos[1])
		if err != nil {
			return err
		}
		var cr api.Criterion
		if err := c.call(ctx, "POST", "/api/v1/tickets/"+key+"/criteria/"+url.PathEscape(pos[2]), body, &cr); err != nil {
			return err
		}
		c.emit(cr, func() { fmt.Fprintf(c.stdout, "%s on %s is %s.\n", cr.Key, key, cr.State) })
		return nil
	})
}
