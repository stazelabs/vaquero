package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/runs"
)

func init() {
	cliCommands["runs"] = cmdRuns
	cliCommands["run"] = cmdRun
}

// runsPath is the runs path of project key, plus a run's name.
func runsPath(key string, name ...string) string {
	parts := []string{"/api/v1/projects", url.PathEscape(strings.ToUpper(key)), "runs"}
	for _, n := range name {
		parts = append(parts, url.PathEscape(n))
	}
	return strings.Join(parts, "/")
}

// stateLabel is a run's state as the CLI shows it.
func stateLabel(s string) string { return runs.State(s).Label() }

// cmdRuns is vaquero runs KEY: one line per run, unmerged first.
func cmdRuns(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero runs KEY")
	pos, err := c.parse(args, 1, 1)
	return c.connected(ctx, err, func() error {
		var out api.Runs
		if err := c.call(ctx, "GET", runsPath(pos[0]), nil, &out); err != nil {
			return err
		}
		c.emit(out, func() {
			if len(out.Runs) == 0 {
				fmt.Fprintln(c.stdout, "No runs yet.")
				return
			}
			rows := [][]string{{"NAME", "STATE", "TICKETS", "BRANCH"}}
			for _, r := range out.Runs {
				rows = append(rows, []string{r.Name, stateLabel(r.State), fmt.Sprint(len(r.Tickets)), r.Branch})
			}
			c.table(rows)
		})
		return nil
	})
}

// runFlags registers every run verb's flags on c, the union that gives
// splitVerb its valued names (VAQ-198).
func runFlags(c *cmd) (branch *string, add, remove *stringList) {
	branch = c.fs.String("branch", "", "the run's branch")
	add, remove = new(stringList), new(stringList)
	c.fs.Var(add, "add", "a ticket to add (repeatable)")
	c.fs.Var(remove, "remove", "a ticket to remove (repeatable)")
	return
}

// cmdRun is vaquero run new|show|edit|delete (VAQ-137).
func cmdRun(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero run new KEY NAME [--branch B] [TICKET...] | show KEY NAME | edit KEY NAME [--add T]... [--remove T]... [--branch B] | delete KEY NAME"
	c := newCmd(stdout, stderr, usage)
	branch, add, remove := runFlags(c)
	verb, rest := splitVerb(args, valuedFlags(c.fs)...)
	takes := map[string][]string{"new": {"branch"}, "edit": {"branch", "add", "remove"}, "show": nil, "delete": nil}
	allowed, known := takes[verb]
	if !known {
		_, err := c.parse(args, 0, -1)
		if err == nil {
			err = usageError{usage: usage}
		}
		return c.finish(err)
	}
	max := 2
	if verb == "new" {
		max = -1
	}
	pos, err := c.parse(rest, 2, max)
	if err == nil {
		err = c.only(verb, allowed...)
	}
	return c.connected(ctx, err, func() error {
		key, name := pos[0], pos[1]
		var r api.Run
		switch verb {
		case "new":
			body := map[string]any{"name": name}
			if c.set("branch") {
				body["branch"] = *branch
			}
			if len(pos) > 2 {
				keys := make([]string, 0, len(pos)-2)
				for _, t := range pos[2:] {
					k, err := canon(t)
					if err != nil {
						return err
					}
					keys = append(keys, k)
				}
				body["tickets"] = keys
			}
			if err := c.call(ctx, "POST", runsPath(key), body, &r); err != nil {
				return err
			}
			c.emit(r, func() { fmt.Fprintf(c.stdout, "Made %s.\n", r.Name) })
		case "edit":
			body := map[string]any{}
			for field, list := range map[string]*stringList{"add": add, "remove": remove} {
				if len(*list) == 0 {
					continue
				}
				keys := make([]string, 0, len(*list))
				for _, t := range *list {
					k, err := canon(t)
					if err != nil {
						return err
					}
					keys = append(keys, k)
				}
				body[field] = keys
			}
			if c.set("branch") {
				body["branch"] = *branch
			}
			if err := c.call(ctx, "PATCH", runsPath(key, name), body, &r); err != nil {
				return err
			}
			c.emit(r, func() { fmt.Fprintf(c.stdout, "Changed %s.\n", r.Name) })
		case "show":
			if err := c.call(ctx, "GET", runsPath(key, name), nil, &r); err != nil {
				return err
			}
			c.emit(r, func() { printRun(c.stdout, r) })
		case "delete":
			// The answer is empty; the name the person typed may be in any case.
			if err := c.call(ctx, "DELETE", runsPath(key, name), nil, nil); err != nil {
				return err
			}
			gone := strings.ToLower(strings.TrimSpace(name))
			c.emit(map[string]any{"ok": true, "name": gone}, func() { fmt.Fprintf(c.stdout, "Removed %s.\n", gone) })
		}
		return nil
	})
}

// printRun writes a run for people.
func printRun(w io.Writer, r api.Run) {
	fmt.Fprintf(w, "%s · %s · %s\n", r.Name, stateLabel(r.State), r.Project)
	fmt.Fprintf(w, "Branch: %s\n", r.Branch)
	if r.Head != "" {
		fmt.Fprintf(w, "Head: %s\n", runs.Short(r.Head))
	}
	fmt.Fprintf(w, "Made by %s · %s\n", r.CreatedBy, r.CreatedAt)
	if r.Note != "" {
		fmt.Fprintln(w, r.Note)
	}
	if r.GitProblem != "" {
		fmt.Fprintln(w, r.GitProblem)
	}
	if len(r.Tickets) == 0 {
		fmt.Fprintln(w, "\nNo tickets in it yet.")
	} else {
		fmt.Fprintln(w, "\nTickets:")
		for _, t := range r.Tickets {
			line := fmt.Sprintf("  %s  %s  %s", t.Key, t.Status, t.Title)
			if len(t.Models) > 0 {
				line += "  (" + strings.Join(t.Models, ", ") + ")"
			}
			fmt.Fprintln(w, line)
		}
	}
	if len(r.Decisions) > 0 {
		fmt.Fprintf(w, "\nDecisions: %s\n", strings.Join(r.Decisions, ", "))
	}
}
