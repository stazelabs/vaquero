//go:build e2e

package e2e

import (
	"context"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The field bar's Tier menu saves, and the chip shows the tier.
func TestTierSelectSaves(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TIE")
	if _, err := env.Deps.Core.UpdateProject(context.Background(), env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Tiered work", "")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TIE-1")
	p.openDetails(`details[data-menu="field-tier"]`)
	p.click(`details[data-menu="field-tier"] button[value="standard"]`)
	p.until(chip("tier") + ` === "Standard"`)
	got, err := env.Deps.R.GetTicket(context.Background(), tk.ID)
	if err != nil || got.Tier != "standard" {
		t.Fatalf("%v tier %q", err, got.Tier)
	}
}
