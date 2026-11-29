//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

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
	// 375 and 768 px: no page wider than the screen, and the project bar's
	// tabs fit inside it with a name each (768 is where the Live tab made
	// the bar overflow).
	for _, width := range []int64{375, 768} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(strconv.FormatInt(width, 10)+"-"+scheme, func(t *testing.T) {
				pg := open(t, env, width, 800)
				pg.scheme(scheme)
				pg.goTo("/p/VAQ/live")
				pg.until(visible(`[data-live-stream]`))
				if w := eval[int64](pg, `document.documentElement.scrollWidth`); w > width {
					t.Fatalf("page is %d px wide at %d", w, width)
				}
				if bad := eval[string](pg, `(function () {
					var nav = document.querySelector('nav[aria-label="Project"]');
					var bar = document.querySelector("[data-top-bar]").getBoundingClientRect();
					if (nav.scrollWidth > nav.clientWidth) { return "the tabs overflow their bar"; }
					var tabs = nav.querySelectorAll("a");
					for (var i = 0; i < tabs.length; i++) {
						var r = tabs[i].getBoundingClientRect();
						if (r.right > bar.right + 0.5 || r.left < bar.left) { return "a tab leaves the bar: " + tabs[i].textContent; }
						if (!tabs[i].getAttribute("title") && tabs[i].textContent.trim() !== "New ticket") { return "a tab has no title"; }
					}
					return "";
				})()`); bad != "" {
					t.Fatal(bad)
				}
			})
		}
	}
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

// Wall mode (X-R11, VAQ-176): w and Escape, no controls, the counts at 64 px
// and no scroll at 1920 by 1080, the stream beside Working now from xl, a
// new event arriving live, light and dark.
func TestE2EWall(t *testing.T) {
	env := webtest.New(t)
	ctx := context.Background()
	var secs atomic.Int64
	clock := func() time.Time { return webtest.Start.Add(time.Duration(secs.Load()) * time.Second) }
	env.Deps.Now, env.Deps.Core.Now = clock, clock
	env.Rebuild()
	f := newProject(t, env, "VAQ")
	tk := f.ticket("Watch it on the wall", "")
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
	for i := 0; i < 40; i++ {
		secs.Add(1)
		f.ticket("Filler "+strconv.Itoa(i), "")
	}

	t.Run("keys", func(t *testing.T) {
		pg := open(t, env, 1280, 800)
		pg.goTo("/live")
		pg.until(visible(`#live`))
		pg.reloaded(func() { pg.key("w") }, `location.search === "?wall=1" && !!document.querySelector("#live[data-wall]")`)
		if eval[bool](pg, `!!document.querySelector("#vq-sidebar")`) {
			t.Fatal("the sidebar is in wall mode")
		}
		pg.reloaded(func() { pg.key("w") }, `location.search === "" && !document.querySelector("#live[data-wall]")`)
		pg.reloaded(func() { pg.key("w") }, `!!document.querySelector("#live[data-wall]")`)
		pg.reloaded(func() { pg.key(kb.Escape) }, `location.search === "" && !document.querySelector("#live[data-wall]")`)
	})
	for _, scheme := range []string{"light", "dark"} {
		t.Run("1920-"+scheme, func(t *testing.T) {
			pg := open(t, env, 1920, 1080)
			pg.scheme(scheme)
			pg.goTo("/live?wall=1")
			pg.until(visible(`[data-live-stream]`))
			if px := eval[string](pg, `getComputedStyle(document.querySelector("[data-live-counts] dd")).fontSize`); px != "64px" {
				t.Fatalf("counts are %s, want 64px", px)
			}
			if eval[bool](pg, `document.documentElement.scrollHeight > window.innerHeight || document.documentElement.scrollWidth > window.innerWidth`) {
				t.Fatal("the wall scrolls")
			}
			if eval[bool](pg, `!!document.querySelector("#live a, #live button, #live input, #live summary")`) {
				t.Fatal("the wall has controls")
			}
			if !eval[bool](pg, `!!document.querySelector("footer") && document.querySelector("footer").getBoundingClientRect().bottom <= window.innerHeight`) {
				t.Fatal("the footer is out of view")
			}
			// Working now on the left, the stream on the right.
			if !eval[bool](pg, `document.querySelector("[data-live-working]").getBoundingClientRect().left < document.querySelector("[data-live-stream]").getBoundingClientRect().left`) {
				t.Fatal("the stream isn't beside Working now")
			}
		})
	}
	// Below xl the stream is under Working now: what waits on the owner is
	// never the part that clips, however many sessions and lines there are.
	t.Run("waiting rows below xl", func(t *testing.T) {
		in := "input"
		for i := 0; i < 12; i++ {
			a, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "agent"+strconv.Itoa(i))
			if err != nil {
				t.Fatal(err)
			}
			secs.Add(1)
			ss, err := env.Deps.Core.StartSession(ctx, a.ID, core.SessionInput{})
			if err != nil {
				t.Fatal(err)
			}
			if i < 3 {
				if _, err := env.Deps.Core.TouchSession(ctx, a.ID, ss.Session.ID, core.SessionState{Waiting: &in}); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, w := range []int64{1024, 1100} {
			pg := open(t, env, w, 700)
			pg.goTo("/live?wall=1")
			pg.until(visible(`[data-live-stream]`))
			pg.until(`document.querySelectorAll('[data-live-working] [data-session-state="terminal"]').length === 3`)
			if !eval[bool](pg, `(function () {
				var sec = document.querySelector("[data-live-working]").getBoundingClientRect();
				var main = document.querySelector("#main").getBoundingClientRect();
				return Array.from(document.querySelectorAll('[data-session-state="terminal"]')).every(function (el) {
					var r = el.getBoundingClientRect();
					return r.height > 0 && r.bottom <= sec.bottom + 1 && r.bottom <= main.bottom + 1;
				});
			})()`) {
				t.Fatalf("a waiting session is clipped at %d px", w)
			}
		}
	})
	t.Run("1280 and live", func(t *testing.T) {
		pg := open(t, env, 1280, 800)
		pg.goTo("/live?wall=1")
		pg.until(visible(`[data-live-stream]`))
		if eval[bool](pg, `document.documentElement.scrollHeight > window.innerHeight`) {
			t.Fatal("the wall scrolls at 1280")
		}
		eval[bool](pg, `window.vqSamePage = true`)
		secs.Add(1)
		f.ticket("Brand new on the wall", "")
		pg.until(`document.querySelector("[data-live-stream]").textContent.includes("Brand new")`)
		if !eval[bool](pg, `window.vqSamePage === true && !!document.querySelector("#live[data-wall]")`) {
			t.Fatal("the page reloaded or left wall mode")
		}
	})
}
