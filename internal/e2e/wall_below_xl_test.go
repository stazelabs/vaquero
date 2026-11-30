//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-264: below xl the wall's stream keeps its heading and three lines, and
// Working now clips at its bottom, waiting sessions first. The waiting
// sessions are created last, so the sort, not creation order, puts them on
// top; what waits on the owner stays inside Working now's visible box, and
// the page doesn't scroll.
func TestE2EWallBelowXLKeepsStream(t *testing.T) {
	env := webtest.New(t)
	ctx := context.Background()
	f := newProject(t, env, "VAQ")
	for i := 0; i < 4; i++ {
		f.ticket("Stream line "+strconv.Itoa(i), "")
	}
	in := "input"
	for i := 0; i < 14; i++ {
		a, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "agent"+strconv.Itoa(i))
		if err != nil {
			t.Fatal(err)
		}
		ss, err := env.Deps.Core.StartSession(ctx, a.ID, core.SessionInput{})
		if err != nil {
			t.Fatal(err)
		}
		if i >= 11 {
			if _, err := env.Deps.Core.TouchSession(ctx, a.ID, ss.Session.ID, core.SessionState{Waiting: &in}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, w := range []int64{1024, 1100} {
		t.Run(strconv.FormatInt(w, 10), func(t *testing.T) {
			pg := open(t, env, w, 800)
			pg.goTo("/live?wall=1")
			pg.until(visible(`[data-live-stream]`))
			pg.until(`document.querySelectorAll('[data-live-working] [data-session-state="terminal"]').length === 3`)
			pg.until(`document.querySelectorAll('[data-stream-line]').length >= 3`)
			if !eval[bool](pg, `(function () {
				var sec = document.querySelector("[data-live-stream]").getBoundingClientRect();
				var h = document.querySelector("#live-stream").getBoundingClientRect();
				var lines = Array.from(document.querySelectorAll("[data-stream-line]")).slice(0, 3);
				return h.height > 0 && h.top >= 0 && h.bottom <= window.innerHeight && lines.length === 3 &&
					lines.every(function (el) {
						var l = el.getBoundingClientRect();
						return l.height > 0 && l.top >= sec.top - 1 && l.bottom <= sec.bottom + 1 && l.bottom <= window.innerHeight;
					});
			})()`) {
				t.Fatal("the stream's heading or its first three lines are outside the stream or the viewport")
			}
			if !eval[bool](pg, `(function () {
				var sec = document.querySelector("[data-live-working]").getBoundingClientRect();
				return Array.from(document.querySelectorAll('[data-live-working] [data-session-state="terminal"]')).every(function (el) {
					var r = el.getBoundingClientRect();
					return r.height > 0 && r.top >= sec.top - 1 && r.bottom <= sec.bottom + 1;
				});
			})()`) {
				t.Fatal("a waiting session is clipped")
			}
			if eval[bool](pg, `document.documentElement.scrollHeight > window.innerHeight || document.documentElement.scrollWidth > window.innerWidth`) {
				t.Fatal("the wall scrolls")
			}
		})
	}
}
