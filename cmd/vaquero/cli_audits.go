package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
)

func init() {
	cliCommands["audit"] = cmdAudit
	cliCommands["audits"] = cmdAudits
}

// auditsPath is the audits path of project key.
func auditsPath(key string) string {
	return "/api/v1/projects/" + url.PathEscape(strings.ToUpper(key)) + "/audits"
}

// auditFlags registers every audit verb's flags on c, the union that gives
// splitVerb its valued names (VAQ-198).
func auditFlags(c *cmd) (commit, note *string, tickets *stringList) {
	commit = c.fs.String("commit", "", "the commit the audit looked at (7 to 64 hexadecimal characters)")
	note = c.fs.String("note", "", "a note of up to 500 characters; - reads standard input")
	tickets = new(stringList)
	c.fs.Var(tickets, "ticket", "a ticket the audit filed (repeatable)")
	return
}

// cmdAudit is vaquero audit record KEY KIND (VAQ-105).
func cmdAudit(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero audit record KEY KIND [--commit SHA] [--note TEXT|-] [--ticket TICKET]..."
	c := newCmd(stdout, stderr, usage)
	commit, note, tickets := auditFlags(c)
	verb, rest := splitVerb(args, valuedFlags(c.fs)...)
	if verb != "record" {
		_, err := c.parse(args, 0, -1)
		if err == nil {
			err = usageError{usage: usage}
		}
		return c.finish(err)
	}
	pos, err := c.parse(rest, 2, 2)
	if err == nil {
		err = c.only(verb, "commit", "note", "ticket")
	}
	return c.connected(ctx, err, func() error {
		key, kind := pos[0], pos[1]
		body := map[string]any{"kind": kind}
		if c.set("commit") {
			body["commit"] = *commit
		}
		if c.set("note") {
			n, err := text(*note)
			if err != nil {
				return err
			}
			body["note"] = n
		}
		if len(*tickets) > 0 {
			keys := make([]string, 0, len(*tickets))
			for _, t := range *tickets {
				k, err := canon(t)
				if err != nil {
					return err
				}
				keys = append(keys, k)
			}
			body["tickets"] = keys
		}
		var a api.Audit
		if err := c.call(ctx, "POST", auditsPath(key), body, &a); err != nil {
			return err
		}
		c.emit(a, func() { fmt.Fprintf(c.stdout, "Recorded the %s audit of %s.\n", a.Kind, a.Project) })
		return nil
	})
}

// shortCommit is a commit as shown: its first 7 characters, "-" for none.
func shortCommit(s string) string {
	if s == "" {
		return "-"
	}
	return s[:min(7, len(s))]
}

// cmdAudits is vaquero audits KEY [--kind KIND] [--limit N].
func cmdAudits(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero audits KEY [--kind KIND] [--limit N]")
	kind := c.fs.String("kind", "", "a kind: qa, hygiene, continuity or docs; adds that kind's history")
	limit := c.fs.Int("limit", 0, "how many records of the history (1 to 100)")
	pos, err := c.parse(args, 1, 1)
	return c.connected(ctx, err, func() error {
		path := auditsPath(pos[0])
		q := url.Values{}
		if c.set("kind") {
			q.Set("kind", *kind)
		}
		if c.set("limit") {
			q.Set("limit", strconv.Itoa(*limit))
		}
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		var out api.Audits
		if err := c.call(ctx, "GET", path, nil, &out); err != nil {
			return err
		}
		c.emit(out, func() {
			rows := [][]string{{"AUDIT", "LAST RUN", "BY", "COMMIT", "TICKETS", "DAYS", "RUNS SINCE"}}
			for _, k := range out.Kinds {
				if k.Last == nil {
					rows = append(rows, []string{core.AuditKindLabel(k.Kind), "never", "-", "-", "-", "-", "-"})
					continue
				}
				rows = append(rows, []string{core.AuditKindLabel(k.Kind), untilWords(k.Last.At), k.Last.By, shortCommit(k.Last.Commit),
					strconv.Itoa(len(k.Last.Tickets)), strconv.Itoa(*k.DaysSince), strconv.Itoa(*k.RunsMergedSince)})
			}
			c.table(rows)
			if c.set("kind") {
				fmt.Fprintln(c.stdout)
				if len(out.History) == 0 {
					fmt.Fprintf(c.stdout, "No %s audit has been recorded.\n", core.AuditKindLabel(strings.ToLower(*kind)))
					return
				}
				h := [][]string{{"AT", "BY", "COMMIT", "TICKETS"}}
				for _, a := range out.History {
					tk := "-"
					if len(a.Tickets) > 0 {
						tk = strings.Join(a.Tickets, ", ")
					}
					h = append(h, []string{untilWords(a.At), a.By, shortCommit(a.Commit), tk})
				}
				c.table(h)
			}
		})
		return nil
	})
}
