package handlers_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

var ulidRE = regexp.MustCompile(`[0-9A-HJKMNP-TV-Z]{26}`)

// eventsWorld is a few events written after the token: a project, two
// tickets, a comment, a link, and a change under an agent's origin.
func eventsWorld(t *testing.T) (e *webtest.Env, c *webtest.Client, tok string, after int64) {
	t.Helper()
	e = webtest.New(t)
	c = e.Client()
	tok = e.Token(t)
	after, _ = e.Deps.R.MaxEventSeq(bg)
	p := project(t, e)
	one := ticket(t, e, p, core.TicketInput{Title: "Board work", Tags: []string{"ui"}})
	two := ticket(t, e, p, core.TicketInput{Title: "Columns"})
	if _, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, one.ID, "Looks good."); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, one.ID, "blocks", core.TicketKey{Project: "VAQ", Number: 2}); err != nil {
		t.Fatal(err)
	}
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	ctx := core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP, Harness: "claude-code", Model: "opus"})
	if _, err := e.Deps.Core.AddComment(ctx, agent.ID, two.ID, "On it."); err != nil {
		t.Fatal(err)
	}
	return e, c, tok, after
}

// TestEventsAPIUnchanged holds today's answer to after= and newest= byte
// for byte (ids and sequence numbers blanked).
func TestEventsAPIUnchanged(t *testing.T) {
	_, c, tok, after := eventsWorld(t)
	var b strings.Builder
	for _, q := range []string{fmt.Sprintf("after=%d", after), "newest=5"} {
		r := c.API("GET", "/api/v1/events?"+q, tok, nil)
		fmt.Fprintf(&b, "GET /api/v1/events?%s -> %d\n%s\n", regexp.MustCompile(`=\d+`).ReplaceAllString(q, "=N"), r.Status, ulidRE.ReplaceAllString(r.Body, "ID"))
	}
	got := regexp.MustCompile(`"seq": ?\d+`).ReplaceAllString(b.String(), `"seq": N`)
	path := filepath.Join("testdata", "events", "unchanged.golden")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("answer changed:\n%s\nwant:\n%s", got, want)
	}
}
