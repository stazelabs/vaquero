//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/handlers"
)

// criterionState is the condition that criterion key's row reads state.
func criterionState(key, state string) string {
	return `(function () { var r = document.querySelector('#criteria [data-criterion="` + key + `"]'); return !!r && r.dataset.state === "` + state + `"; })()`
}

// TestCriteriaMarkMet (VAQ-331): the owner marks a criterion met with a
// note from the ticket page, and a criterion an agent marks meanwhile
// shows on the open page through the live stream, with no reload.
func TestCriteriaMarkMet(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "CRT", "Export it.\n\n## Acceptance criteria\n\n- Exports include attachments\n- Imports keep ids\n")
		tok := env.Token(t)
		p := openSized(t, env, w, sc)
		p.goTo("/t/CRT-1")
		p.until(criterionState("AC-1", "open") + " && " + criterionState("AC-2", "open"))

		p.openDetails(`details[data-menu="met-AC-1"]`)
		p.until(`document.activeElement === document.getElementById("crit-AC-1-target")`)
		eval[bool](p, `(document.getElementById("crit-AC-1-kind").value = "note", true)`)
		p.typeInto(`#crit-AC-1-target`, "Seen it work.")
		p.reloaded(func() { p.click(`details[data-menu="met-AC-1"] button[type="submit"]`) }, criterionState("AC-1", "met"))
		p.until(`!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("AC-1 marked met.") >= 0`)
		if !eval[bool](p, `document.querySelector('[data-criterion="AC-1"] [data-evidence="note"]').textContent.indexOf("Seen it work.") >= 0`) {
			t.Error("the note isn't on the row")
		}

		// An agent marks AC-2: the open page follows, no reload.
		eval[bool](p, `window.vqSamePage = true`)
		c := env.Client()
		c.Agent = "builder"
		if r := c.API("POST", "/api/v1/tickets/CRT-1/criteria/AC-2", tok, map[string]any{"state": "met", "note": "Ran the import."}); r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		p.until(criterionState("AC-2", "met") + ` && document.querySelector("[data-criteria-count]").textContent.indexOf("2 of 2 met") >= 0`)
		if !eval[bool](p, `window.vqSamePage === true`) {
			t.Error("the page reloaded")
		}
		if !eval[bool](p, `document.querySelector('[data-criterion="AC-2"]').textContent.indexOf("builder") >= 0`) {
			t.Error("the agent's evidence doesn't name it")
		}
		if got := f.now(f.tickets[0].ID).Version; got != f.tickets[0].Version {
			t.Errorf("marking moved the version to %d", got)
		}
		p.endChecks(w)
	})
}

// TestEditorAfterMarkingSave (Review Focus 3): a description save that
// adds markers leaves the editor, opened again, holding the marked text;
// editing again and saving neither marks twice nor conflicts.
func TestEditorAfterMarkingSave(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "MRK", "Intro.")
		p := openSized(t, env, w, sc)
		p.goTo("/t/MRK-1")
		const desc = `#ticket-desc textarea`
		p.click(`[data-desc-edit]`)
		p.mounted(desc)
		p.typeText(desc, "\n\n## Acceptance criteria\n\n- Exports work\n- Imports work")
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(`!document.querySelector("#ticket-desc textarea") && !!document.querySelector('#criteria [data-criterion="AC-2"]')`)
		const marked = "Intro.\n\n## Acceptance criteria\n\n- AC-1: Exports work\n- AC-2: Imports work"
		if got := f.now(f.tickets[0].ID).Body; got != marked {
			t.Fatalf("saved %q, want %q", got, marked)
		}
		if !eval[bool](p, `document.querySelector("#ticket-desc").textContent.indexOf("AC-1: Exports work") >= 0`) {
			t.Error("the description shows the text unmarked")
		}

		p.click(`[data-desc-edit]`)
		p.mounted(desc)
		if got := p.value(desc); got != marked {
			t.Fatalf("the editor holds %q, want %q", got, marked)
		}
		if !eval[bool](p, `(function () { var t = document.querySelector("#ticket-desc textarea"); var s = t.vqView.state.doc.toString(); return s.indexOf("AC-1: Exports work") >= 0 && s.indexOf("AC-2: Imports work") >= 0; })()`) {
			t.Error("the editor's document isn't the marked text")
		}
		p.typeInto(desc, " too")
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(`!document.querySelector("#ticket-desc textarea")`)
		if eval[bool](p, `!!document.getElementById("vq-toast") && document.getElementById("vq-toast").hasAttribute("data-sticky")`) {
			t.Fatalf("an error toast: %s", eval[string](p, `document.getElementById("vq-toast").textContent`))
		}
		got := f.now(f.tickets[0].ID)
		if want := marked + " too"; got.Body != want {
			t.Fatalf("saved %q, want %q", got.Body, want)
		}
		if n := strings.Count(got.Body, "AC-"); n != 2 {
			t.Errorf("%d markers in %q", n, got.Body)
		}
		if got.Version != f.tickets[0].Version+2 {
			t.Errorf("version %d after two saves from %d", got.Version, f.tickets[0].Version)
		}
		p.until(`document.querySelector('#criteria [data-criterion="AC-2"]').textContent.indexOf("Imports work too") >= 0`)
		p.endChecks(w)
	})
}

// TestCriteriaBusyRetryWaitsForAnOpenForm (VAQ-334): a criteria part the
// busy repository left unchecked asks once more a moment later, and that
// retry waits, as any live refresh does, while a Mark met form in it is
// open with a note typed; once the form closes the part refreshes, checked.
func TestCriteriaBusyRetryWaitsForAnOpenForm(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a.md", "a", "first")
	env, f, _ := editorFixture(t, "CRT", "Export it.\n\n## Acceptance criteria\n\n- Exports include attachments\n- Imports keep ids\n")
	ctx := context.Background()
	dir := r.Dir
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	ev := []core.Evidence{{Kind: core.EvidenceTest, Target: "x_test.go:TestExport"}}
	if _, err := env.Deps.Core.SetCriterion(ctx, env.Deps.Actor.ID, f.tickets[0].ID, 1, core.CriterionMet, ev, ""); err != nil {
		t.Fatal(err)
	}
	env.Deps.GitGate = handlers.NewGitGate(0)
	env.Rebuild()
	p := openSized(t, env, 1280, "light")
	p.goTo("/t/CRT-1")
	p.until(`!!document.querySelector("#criteria[data-vq-retry]") && document.getElementById("criteria").textContent.indexOf("The repository is busy.") >= 0`)

	p.openDetails(`details[data-menu="met-AC-2"]`)
	p.until(`document.activeElement === document.getElementById("crit-AC-2-target")`)
	eval[bool](p, `(document.getElementById("crit-AC-2-kind").value = "note", true)`)
	p.typeInto(`#crit-AC-2-target`, "Half typed")
	env.Deps.GitGate = handlers.NewGitGate(handlers.MaxGitBatches)
	env.Rebuild()
	// The retry comes back while the form is open: held, the note kept.
	p.until(`document.getElementById("criteria").dataset.vqDeferred === "1"`)
	if got := eval[string](p, `document.getElementById("crit-AC-2-target").value`); got != "Half typed" {
		t.Fatalf("the note is %q", got)
	}
	p.key("\x1b") // Escape closes the form; the held refresh goes out
	p.until(`!document.querySelector("#criteria[data-vq-retry]") && document.getElementById("criteria").textContent.indexOf("The repository is busy.") < 0 && document.getElementById("criteria").textContent.indexOf("Not on main yet.") >= 0`)
	p.endChecks(1280)
}
