//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The sidebar's Now group (VAQ-233): drawn at 640 px (in the drawer), 960
// and 1280 px, light and dark; a session's change that writes no event
// reaches it through the stream's sessions event, without a reload; and
// the group comes and goes with the sessions.
func TestE2ENowGroup(t *testing.T) {
	env := webtest.New(t)
	ctx := context.Background()
	// A clock that moves a second on each tick(), so every touch moves the
	// sessions' mark (webtest's clock stands still).
	var secs atomic.Int64
	clock := func() time.Time { return webtest.Start.Add(time.Duration(secs.Load()) * time.Second) }
	tick := func() { secs.Add(1) }
	env.Deps.Now, env.Deps.Core.Now = clock, clock
	env.Rebuild()
	f := newProject(t, env, "VAQ")
	tk := f.ticket("Draw the Now group", "")
	agent, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	touch := func(s gen.Session, waiting string) {
		t.Helper()
		tick()
		if _, err := env.Deps.Core.TouchSession(ctx, env.Deps.Actor.ID, s.ID, core.SessionState{Waiting: &waiting}); err != nil {
			t.Fatal(err)
		}
	}
	start := func() gen.Session {
		t.Helper()
		tick()
		s, err := env.Deps.Core.StartSession(ctx, agent.ID, core.SessionInput{})
		if err != nil {
			t.Fatal(err)
		}
		return s.Session
	}
	s := start()
	if _, err := env.Deps.Core.Claim(core.WithOrigin(ctx, core.Origin{SessionID: s.ID}), agent.ID, tk.ID, 0); err != nil {
		t.Fatal(err)
	}

	const row = `#vq-now [data-now-session="claude"]`
	end := `document.querySelector(` + js(row+` [data-now-end]`) + `).textContent`
	// The dot's colour is the state's token.
	dotIs := func(token string) string {
		return `(function () {
			var d = document.createElement("div");
			d.style.color = "var(--color-` + token + `)";
			document.body.appendChild(d);
			var want = getComputedStyle(d).color;
			d.remove();
			return getComputedStyle(document.querySelector(` + js(row+` [data-now-dot]`) + `)).backgroundColor === want;
		})()`
	}
	for _, width := range []int64{640, 960, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(strconv.FormatInt(width, 10)+"-"+scheme, func(t *testing.T) {
				pg := open(t, env, width, 800)
				pg.scheme(scheme)
				pg.goTo("/p/VAQ")
				if width < 768 {
					pg.click(`[data-menu-button]`)
					pg.until(visible(sidebarSel))
				}
				pg.until(visible(row))
				if got := eval[string](pg, `document.querySelector("[data-now-count]").textContent`); got != "1" {
					t.Fatalf("count %q, want 1", got)
				}
				if got := eval[string](pg, `document.querySelector(`+js(row+` [data-now-ticket]`)+`).textContent`); got != "1" {
					t.Fatalf("ticket number %q, want 1", got)
				}
				if got := eval[string](pg, `document.querySelector(`+js(row)+`).getAttribute("href")`); got != "/p/VAQ#session-claude" {
					t.Fatalf("row links %q", got)
				}
				if !eval[bool](pg, dotIs("muted")) {
					t.Error("a working session's dot isn't muted")
				}
				// The Now group sits between Activity and Projects, inside
				// the sidebar, its row 26 px and nothing wider than it.
				if bad := eval[string](pg, `(function () {
					var side = document.querySelector(`+js(sidebarSel)+`).getBoundingClientRect();
					var r = document.querySelector(`+js(row)+`).getBoundingClientRect();
					var act = document.querySelector(`+js(sidebarSel+` a[href="/activity"]`)+`).getBoundingClientRect();
					var proj = document.querySelector(`+js(sidebarSel+` > h2`)+`).getBoundingClientRect();
					if (Math.round(r.height) !== 26) { return "row is " + r.height + " px high"; }
					if (r.right > side.right + 0.5 || r.left < side.left - 0.5) { return "row leaves the sidebar"; }
					if (!(act.bottom <= r.top && r.bottom <= proj.top)) { return "the group isn't between Activity and Projects"; }
					return "";
				})()`); bad != "" {
					t.Fatal(bad)
				}
				shot(t, pg, sidebarSel, "now-"+strconv.FormatInt(width, 10)+"-"+scheme)

				// A touch to waiting on input writes no event; the stream's
				// sessions event refreshes the group in place.
				eval[bool](pg, `window.vqSamePage = true`)
				touch(s, core.WaitingInput)
				pg.until(end + ` === "terminal"`)
				if !eval[bool](pg, `window.vqSamePage === true`) {
					t.Fatal("the page reloaded")
				}
				if !eval[bool](pg, dotIs("accent")) {
					t.Error("a terminal wait's dot isn't accent")
				}
				touch(s, "")
				pg.until(end + ` !== "terminal"`)
			})
		}
	}

	// With no session live the group is absent; a session starting puts it
	// in, and its end takes it out, all without a reload.
	t.Run("comes and goes", func(t *testing.T) {
		tick()
		if err := env.Deps.Core.EndSession(ctx, env.Deps.Actor.ID, s.ID); err != nil {
			t.Fatal(err)
		}
		pg := open(t, env, 1280, 800)
		pg.goTo("/p/VAQ")
		if eval[bool](pg, `!!document.getElementById("vq-now")`) {
			t.Fatal("a Now group with no session live")
		}
		eval[bool](pg, `window.vqSamePage = true`)
		again := start()
		pg.until(`!!document.querySelector(` + js(`#vq-now [data-now-session="claude"]`) + `)`)
		tick()
		if err := env.Deps.Core.EndSession(ctx, env.Deps.Actor.ID, again.ID); err != nil {
			t.Fatal(err)
		}
		pg.until(`!document.getElementById("vq-now")`)
		if !eval[bool](pg, `window.vqSamePage === true`) {
			t.Fatal("the page reloaded")
		}
	})
}
