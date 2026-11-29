//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The Live page (VAQ-176): the pane's order at 640 px (scope, counts,
// Waiting on you, Working now, Stream), three columns from 1280 px, no page
// wider than 375 px, a session starting and an event arriving without a
// reload, and g v from a ticket, light and dark.
func TestE2ELive(t *testing.T) {
	env := webtest.New(t)
	ctx := context.Background()
	var secs atomic.Int64
	clock := func() time.Time { return webtest.Start.Add(time.Duration(secs.Load()) * time.Second) }
	env.Deps.Now, env.Deps.Core.Now = clock, clock
	env.Rebuild()
	f := newProject(t, env, "VAQ")
	tk := f.ticket("Watch it live", "")
	agent, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	secs.Add(1)
	s, err := env.Deps.Core.StartSession(ctx, agent.ID, core.SessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.Claim(core.WithOrigin(ctx, core.Origin{SessionID: s.Session.ID}), agent.ID, tk.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.AskDecision(ctx, agent.ID, core.DecisionInput{ProjectID: f.project.ID, TicketIDs: []string{tk.ID},
		Kind: core.DecisionQuestion, Question: "Which way?", Options: []core.Option{{Label: "Left"}, {Label: "Right"}}}); err != nil {
		t.Fatal(err)
	}

	tops := `(function () {
		var q = function (s) { return document.querySelector(s).getBoundingClientRect(); };
		return JSON.stringify({scope: q("[data-live-scope]").top, counts: q("[data-live-counts]").top,
			waiting: q("[data-live-waiting]").top, working: q("[data-live-working]").top, stream: q("[data-live-stream]").top,
			wl: q("[data-live-waiting]").left, kl: q("[data-live-working]").left, sl: q("[data-live-stream]").left});
	})()`
	type geo struct{ Scope, Counts, Waiting, Working, Stream, WL, KL, SL float64 }
	read := func(pg *page) geo {
		var g geo
		if err := json.Unmarshal([]byte(eval[string](pg, tops)), &g); err != nil {
			t.Fatal(err)
		}
		return g
	}
	for _, scheme := range []string{"light", "dark"} {
		t.Run("640-"+scheme, func(t *testing.T) {
			pg := open(t, env, 640, 900)
			pg.scheme(scheme)
			pg.goTo("/live")
			pg.until(visible(`[data-live-stream]`))
			g := read(pg)
			if !(g.Scope < g.Counts && g.Counts < g.Waiting && g.Waiting < g.Working && g.Working < g.Stream) {
				t.Fatalf("order at 640 px: %+v", g)
			}
			if w := eval[int64](pg, `document.documentElement.scrollWidth`); w > 640 {
				t.Fatalf("page is %d px wide at 640", w)
			}
			// The last-action line is drawn at pane width.
			pg.until(`!!document.querySelector("[data-live-working] [data-now-last]") && document.querySelector("[data-live-working] [data-now-last]").checkVisibility()`)
		})
		t.Run("1280-"+scheme, func(t *testing.T) {
			pg := open(t, env, 1280, 900)
			pg.scheme(scheme)
			pg.goTo("/p/VAQ/live")
			pg.until(visible(`[data-live-stream]`))
			g := read(pg)
			if !(g.Counts < g.Working && abs(g.Working-g.Stream) < 2 && abs(g.Stream-g.Waiting) < 2 && g.KL < g.SL && g.SL < g.WL) {
				t.Fatalf("three columns at 1280 px: %+v", g)
			}
		})
	}
	t.Run("375", func(t *testing.T) {
		pg := open(t, env, 375, 800)
		pg.goTo("/live")
		pg.until(visible(`[data-live-stream]`))
		if w := eval[int64](pg, `document.documentElement.scrollWidth`); w > 375 {
			t.Fatalf("page is %d px wide at 375", w)
		}
	})
	t.Run("live changes", func(t *testing.T) {
		pg := open(t, env, 640, 900)
		pg.goTo("/live")
		pg.until(visible(`[data-live-stream]`))
		eval[bool](pg, `window.vqSamePage = true`)
		lines := eval[int64](pg, `document.querySelectorAll("[data-stream-line]").length`)
		other, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "codex")
		if err != nil {
			t.Fatal(err)
		}
		secs.Add(1)
		if _, err := env.Deps.Core.StartSession(ctx, other.ID, core.SessionInput{}); err != nil {
			t.Fatal(err)
		}
		pg.until(`!!document.querySelector('[data-live-working] [data-session="codex"]')`)
		secs.Add(1)
		f.ticket("Another one", "")
		pg.until(`document.querySelectorAll("[data-stream-line]").length > ` + strconv.FormatInt(lines, 10))
		if !eval[bool](pg, `window.vqSamePage === true`) {
			t.Fatal("the page reloaded")
		}
	})
	t.Run("g v", func(t *testing.T) {
		pg := open(t, env, 1280, 800)
		pg.goTo("/t/VAQ-1")
		pg.reloaded(func() { pg.key("g"); pg.key("v") }, `location.pathname === "/p/VAQ/live"`)
		pg.reloaded(func() { pg.key("g"); pg.key("a") }, `location.pathname === "/p/VAQ/activity"`)
		pg.goTo("/inbox")
		pg.reloaded(func() { pg.key("g"); pg.key("v") }, `location.pathname === "/live"`)
	})
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
