package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
)

func init() {
	cliCommands["worklog"] = cmdWorklog
}

// workLogLine is how much of an entry's first line a list shows.
const workLogLine = 80

// cmdWorklog is vaquero worklog new|list (VAQ-182). It isn't called log:
// vaquero logs already means the server's log.
func cmdWorklog(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero worklog new TICKET TEXT|- | list TICKET"
	verb, rest := splitVerb(args)
	c := newCmd(stdout, stderr, usage)
	switch verb {
	case "new":
		return worklogNew(ctx, stdout, stderr, rest)
	case "list":
		return worklogList(ctx, stdout, stderr, rest)
	}
	_, err := c.parse(args, 0, -1)
	if err == nil {
		err = usageError{usage: usage}
	}
	return c.finish(err)
}

// worklogNew is vaquero worklog new TICKET TEXT (TEXT - reads standard
// input).
func worklogNew(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero worklog new TICKET TEXT  (TEXT - reads standard input)")
	pos, err := c.parse(args, 2, 2)
	return c.connected(ctx, err, func() error {
		key, err := canon(pos[0])
		if err != nil {
			return err
		}
		body, err := text(pos[1])
		if err != nil {
			return err
		}
		var e api.WorkLogEntry
		if err := c.call(ctx, "POST", "/api/v1/tickets/"+key+"/work-log", map[string]string{"body": body}, &e); err != nil {
			return err
		}
		c.emit(e, func() { fmt.Fprintf(c.stdout, "Logged on %s.\n", key) })
		return nil
	})
}

// worklogList is vaquero worklog list TICKET: newest first, one line each.
func worklogList(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero worklog list TICKET")
	pos, err := c.parse(args, 1, 1)
	return c.connected(ctx, err, func() error {
		key, err := canon(pos[0])
		if err != nil {
			return err
		}
		var wl api.WorkLog
		if err := c.call(ctx, "GET", "/api/v1/tickets/"+key+"/work-log", nil, &wl); err != nil {
			return err
		}
		c.emit(wl, func() {
			if len(wl.Entries) == 0 {
				fmt.Fprintf(c.stdout, "No work logged on %s yet.\n", key)
				return
			}
			rows := make([][]string, 0, len(wl.Entries))
			for _, e := range wl.Entries {
				first, _, _ := strings.Cut(e.Body, "\n")
				if r := []rune(first); len(r) > workLogLine {
					first = string(r[:workLogLine])
				}
				rows = append(rows, []string{untilWords(e.At), e.Author, first})
			}
			c.table(rows)
		})
		return nil
	})
}
