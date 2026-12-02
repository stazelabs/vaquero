//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// trailProject is a project whose trail has a found ruling and an open
// assumption with a long question, asked by an agent.
func trailProject(t *testing.T, env *webtest.Env, key string) string {
	t.Helper()
	ctx := context.Background()
	f := newProject(t, env, key)
	a, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.RecordRuling(ctx, a.ID, core.DecisionInput{ProjectID: f.project.ID, Kind: core.DecisionRuling,
		Question: "Which licence?", Basis: core.BasisFound, Source: "docs/decisions/0001-licence-and-distribution.md"}, core.Answer{Text: "Apache 2.0"}); err != nil {
		t.Fatal(err)
	}
	d, err := env.Deps.Core.AskDecision(ctx, a.ID, core.DecisionInput{ProjectID: f.project.ID, Kind: core.DecisionQuestion,
		Question: "Assumed: everything lives in one SQLite file next to the binary, with backups taken before every destructive change.",
		Basis:    core.BasisAssumed, Source: "brief rev 1"})
	if err != nil {
		t.Fatal(err)
	}
	return d.ID
}

// TestE2ETrailConfirm (VAQ-345): Confirm on an open assumption answers it
// in place; the card leaves and the entry reads as confirmed.
func TestE2ETrailConfirm(t *testing.T) {
	env := webtest.New(t)
	id := trailProject(t, env, "TRL")
	p := open(t, env, 1280, 900)
	p.goTo("/p/TRL/trail")
	p.until(`!!document.querySelector("[data-assumption-confirm]")`)
	p.click(`[data-assumption-confirm]`)
	p.until(`!document.querySelector("[data-assumption-confirm]") && document.getElementById("trail").textContent.includes("Confirmed")`)
	d, err := env.Deps.R.GetDecision(context.Background(), id)
	if err != nil || d.State != "answered" || d.Answer != "Confirm" || d.AnsweredBy.String != env.Deps.Actor.ID {
		t.Fatalf("%+v %v", d, err)
	}
}

// TestE2ETrailWidths: the trail with an assumption's card fits at 320,
// 375, 768 and 1280 px, light and dark.
func TestE2ETrailWidths(t *testing.T) {
	env := webtest.New(t)
	trailProject(t, env, "TRW")
	for _, width := range []int64{320, 375, 768, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p.goTo("/p/TRW/trail")
				p.until(`!!document.querySelector("[data-assumption-change] textarea")`)
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Errorf("the trail is wide at %d px", width)
				}
			})
		}
	}
}
