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
// for byte (ids and sequence numbers blanked), with the headers old callers
// read: Vaquero-Seq, which they poll on, and Vaquero-More (X-R14).
func TestEventsAPIUnchanged(t *testing.T) {
	_, c, tok, after := eventsWorld(t)
	var b strings.Builder
	for _, q := range []string{fmt.Sprintf("after=%d", after), "newest=5"} {
		r := c.API("GET", "/api/v1/events?"+q, tok, nil)
		more := r.Header.Get("Vaquero-More")
		if more == "" {
			more = "none"
		}
		fmt.Fprintf(&b, "GET /api/v1/events?%s -> %d\nVaquero-Seq: %s\nVaquero-More: %s\n%s\n", regexp.MustCompile(`=\d+`).ReplaceAllString(q, "=N"), r.Status,
			regexp.MustCompile(`\d+`).ReplaceAllString(r.Header.Get("Vaquero-Seq"), "N"), more, ulidRE.ReplaceAllString(r.Body, "ID"))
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

// Plain /events says when more lie in the direction read (X-R14): newest=N
// and after=SEQ with a limit, by reading one past it.
func TestEventsAPIMoreWithoutFilters(t *testing.T) {
	_, c, tok, after := eventsWorld(t)
	for _, tc := range []struct {
		q    string
		n    int
		more bool
	}{
		{fmt.Sprintf("after=%d&limit=2", after), 2, true},
		{"newest=2", 2, true},
		{fmt.Sprintf("after=%d", after), -1, false},
		{"newest=100", -1, false},
	} {
		r := c.API("GET", "/api/v1/events?"+tc.q, tok, nil)
		if got := r.Header.Get("Vaquero-More") == "true"; got != tc.more {
			t.Errorf("%s: More %v, want %v", tc.q, got, tc.more)
		}
		if tc.n >= 0 {
			if got := strings.Count(r.Body, `"seq"`); got != tc.n {
				t.Errorf("%s: %d events, want %d", tc.q, got, tc.n)
			}
		}
	}
}
