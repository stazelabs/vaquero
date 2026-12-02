package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
)

// cmdBrief reads and writes a project's brief (VAQ-344), as cmdPlan does a
// ticket's plan: brief show prints the current revision (or --revision N),
// brief save sends a whole new text from a file or standard input. Saving
// over an existing brief needs --revision, the revision read; a stale one
// exits 3 and prints the brief as it is now.
func cmdBrief(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero brief show KEY [--revision N] | save KEY FILE|- [--revision N]"
	c := newCmd(stdout, stderr, usage)
	revision := c.fs.Int64("revision", 0, "show: that revision; save: the revision you read (leave it out for a new brief)")
	pos, err := c.parse(args, 2, 3)
	if err != nil {
		return c.finish(err)
	}
	if c.set("revision") && *revision < 1 {
		return c.finish(usageError{usage: usage, hint: "--revision is a brief revision, 1 or more"})
	}
	var b api.Brief
	c.printCurrent = func(raw json.RawMessage) {
		var cur api.Brief
		if json.Unmarshal(raw, &cur) == nil {
			printBrief(c.stdout, cur)
		}
	}
	path := func(key string) string {
		return "/api/v1/projects/" + url.PathEscape(strings.ToUpper(key)) + "/brief"
	}
	switch pos[0] {
	case "show":
		if len(pos) != 2 {
			return c.finish(usageError{usage: usage})
		}
		return c.connected(ctx, nil, func() error {
			p := path(pos[1])
			if *revision > 0 {
				p += "?revision=" + strconv.FormatInt(*revision, 10)
			}
			if err := c.call(ctx, "GET", p, nil, &b); err != nil {
				return err
			}
			c.emit(b, func() { printBrief(c.stdout, b) })
			return nil
		})
	case "save":
		if len(pos) != 3 {
			return c.finish(usageError{usage: usage})
		}
		return c.connected(ctx, nil, func() error {
			body, err := planText(pos[2])
			if err != nil {
				return err
			}
			in := map[string]any{"body": body}
			if *revision > 0 {
				in["revision"] = *revision
			}
			if err := c.call(ctx, "PUT", path(pos[1]), in, &b); err != nil {
				return err
			}
			c.emit(b, func() { fmt.Fprintf(c.stdout, "Saved the brief for %s (revision %d).\n", b.Project, b.Revision) })
			return nil
		})
	}
	return c.finish(usageError{usage: usage})
}

// printBrief writes a brief's revision line, then its text.
func printBrief(w io.Writer, b api.Brief) {
	fmt.Fprintf(w, "%s brief · Revision %d · %s · %s\n\n%s\n", b.Project, b.Revision, b.UpdatedBy, b.UpdatedAt, b.Body)
}
