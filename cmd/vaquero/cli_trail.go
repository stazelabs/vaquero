package main

import (
	"context"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/units"
)

// cmdTrail prints a project's trail (VAQ-345), oldest first: what was
// decided, called by an agent or assumed, and the brief's revisions.
// --kind shows one kind alone.
func cmdTrail(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	c := newCmd(stdout, stderr, "vaquero trail KEY [--kind decided|called|assumed] [--limit N]")
	kind := c.fs.String("kind", "", "decided, called or assumed")
	limit := c.fs.Int("limit", 500, "at most this many, the newest")
	pos, err := c.parse(args, 1, 1)
	return c.connected(ctx, err, func() error {
		q := url.Values{"limit": {strconv.Itoa(*limit)}}
		if *kind != "" {
			q.Set("kind", *kind)
		}
		var es []api.TrailEntry
		if err := c.call(ctx, "GET", "/api/v1/projects/"+url.PathEscape(strings.ToUpper(pos[0]))+"/trail?"+q.Encode(), nil, &es); err != nil {
			return err
		}
		c.emit(es, func() {
			rows := [][]string{{"WHEN", "KIND", "ID", "WHAT", "ANSWER", "WHO"}}
			for _, e := range es {
				rows = append(rows, trailRow(e))
			}
			c.table(rows)
		})
		return nil
	})
}

// trailRow is one entry as a table row: a found decision's kind reads
// "found" and its WHO names the source; an assumption's names where it was
// written.
func trailRow(e api.TrailEntry) []string {
	if e.Kind == "brief" {
		return []string{e.At, "brief", "", "Revision " + strconv.FormatInt(e.Revision, 10) + " of the brief", "", e.By}
	}
	kind, who := e.Kind, e.AskedBy
	switch {
	case e.Kind == "decided" && e.Basis == "found":
		kind, who = "found", e.AskedBy+", from "+e.Source
	case e.Kind == "assumed" && e.Source != "":
		who = e.AskedBy + ", in " + e.Source
	case e.Kind == "decided":
		who = e.AnsweredBy
		if e.RelayedBy != "" {
			who += " (relayed by " + e.RelayedBy + ")"
		}
	}
	q := e.Question
	if i := strings.IndexByte(q, '\n'); i >= 0 {
		q = q[:i]
	}
	return []string{e.At, kind, e.Decision, units.Clip(q, 60), units.Clip(e.Answer, 40), units.Clip(who, 60)}
}
