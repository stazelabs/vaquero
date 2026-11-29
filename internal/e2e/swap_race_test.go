//go:build e2e

package e2e

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The final review's I1: htmx resolves an hx-target when the request is
// sent, so a live refresh that replaces the target before the answer comes
// back would leave the answer to a detached element. Each test here holds
// one request, lands the other first, then lets the held one come back.

// inFlight is true while a request sent from inside el is on its way.
func inFlight(el string) string {
	return `(` + el + `.classList.contains("htmx-request") || !!` + el + `.querySelector(".htmx-request"))`
}

// noStream keeps the live stream away, so only the test's own refresh
// lands and nothing else can repair a lost answer.
func noStream(p *page) {
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
}

// A chip saved while the head refreshes: the answer reaches the live head,
// and the version it carries moves on with it.
func TestE2EChipSaveSurvivesARefresh(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "RAC")
	tk := f.ticket("Race it", "Todo")
	p := open(t, env, 1280, 900)
	noStream(p)
	p.goTo("/t/RAC-1")
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == "/t/RAC-1/fields" })
	p.openDetails(`details[data-menu="field-status"]`)
	eval[bool](p, `(window.vqOld = document.getElementById("ticket-head"), true)`)
	p.click(`details[data-menu="field-status"] button[value="` + f.status["In progress"].ID + `"]`)
	p.until(inFlight("window.vqOld"))
	eval[bool](p, `(document.querySelectorAll("details[data-menu][open]").forEach(function (d) { d.open = false; }), document.activeElement && document.activeElement.blur(), htmx.trigger(window.vqOld, "vq:change"), true)`)
	p.until(`document.getElementById("ticket-head") !== window.vqOld`)
	release()
	p.until(chip("status") + ` === "In progress"`)
	if got := f.now(tk.ID); got.StatusID != f.status["In progress"].ID {
		t.Fatalf("status %s, want In progress", got.StatusID)
	}
	// The answer, not the refresh, is what shows: the head is at the
	// saved version.
	want := f.now(tk.ID).Version
	p.until(`document.getElementById("ticket-head").dataset.version === ` + js(strconv.FormatInt(want, 10)))
}

// A retargeted answer asks the whole busy rule, as a refresh does: with a
// menu open in the live head, the chip's answer waits, the menu stays open,
// and the head refreshes once it closes.
func TestE2ERetargetedAnswerWaitsForAnOpenMenu(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "RAC")
	f.ticket("Race it", "Todo")
	p := open(t, env, 1280, 900)
	noStream(p)
	p.goTo("/t/RAC-1")
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == "/t/RAC-1/fields" })
	p.openDetails(`details[data-menu="field-status"]`)
	eval[bool](p, `(window.vqOld = document.getElementById("ticket-head"), true)`)
	p.click(`details[data-menu="field-status"] button[value="` + f.status["In progress"].ID + `"]`)
	p.until(inFlight("window.vqOld"))
	eval[bool](p, `(document.querySelectorAll("details[data-menu][open]").forEach(function (d) { d.open = false; }), document.activeElement && document.activeElement.blur(), htmx.trigger(window.vqOld, "vq:change"), true)`)
	p.until(`document.getElementById("ticket-head") !== window.vqOld`)
	p.openDetails(`details[data-menu="field-priority"]`)
	eval[bool](p, `(window.vqLive = document.getElementById("ticket-head"), true)`)
	release()
	p.until(`!window.vqOld.querySelector(".htmx-request") && !window.vqOld.classList.contains("htmx-request")`)
	p.until(`window.vqLive.hasAttribute("data-vq-deferred")`)
	if !eval[bool](p, `document.getElementById("ticket-head") === window.vqLive && document.querySelector('details[data-menu="field-priority"]').open`) {
		t.Fatal("the answer swapped the head under an open menu")
	}
	eval[bool](p, `(document.querySelector('details[data-menu="field-priority"]').open = false, true)`)
	p.until(chip("status") + ` === "In progress"`)
}

// Edit plan clicked while #plan refreshes: the editor opens in the live
// part.
func TestE2EPlanEditSurvivesARefresh(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "RAC")
	f.ticket("Race it", "Todo")
	p := open(t, env, 1280, 900)
	noStream(p)
	p.goTo("/t/RAC-1")
	p.click(`[role="tab"][data-tab="plan"]`)
	release := p.srv.holdWhen(t, func(r *http.Request) bool {
		return r.Method == "GET" && r.URL.Path == "/t/RAC-1" && r.URL.Query().Get("edit") == "plan"
	})
	eval[bool](p, `(window.vqOld = document.getElementById("plan"), true)`)
	p.click(`[data-plan-edit]`)
	p.until(inFlight("window.vqOld"))
	eval[bool](p, `(document.activeElement && document.activeElement.blur(), htmx.trigger(window.vqOld, "vq:change"), true)`)
	p.until(`document.getElementById("plan") !== window.vqOld`)
	release()
	p.until(`!!document.querySelector("#plan [data-plan-form] textarea")`)
}

// The other order: a refresh of #plan is on its way when the editor opens.
// The refresh, landing after, leaves the open editor alone.
func TestE2EPlanRefreshAfterTheEditorOpens(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "RAC")
	f.ticket("Race it", "Todo")
	p := open(t, env, 1280, 900)
	noStream(p)
	p.goTo("/t/RAC-1")
	p.click(`[role="tab"][data-tab="plan"]`)
	release := p.srv.holdWhen(t, func(r *http.Request) bool {
		return r.Method == "GET" && r.URL.Path == "/t/RAC-1" && r.URL.Query().Get("edit") == ""
	})
	eval[bool](p, `(window.vqOld = document.getElementById("plan"), htmx.trigger(window.vqOld, "vq:change"), true)`)
	p.until(inFlight("window.vqOld"))
	p.click(`[data-plan-edit]`)
	p.until(`!!document.querySelector("#plan [data-plan-form] textarea")`)
	n := p.srv.requests("GET /t/RAC-1")
	release()
	p.until(`!window.vqOld.classList.contains("htmx-request")`)
	p.until(`document.getElementById("plan").hasAttribute("data-vq-deferred")`)
	if !eval[bool](p, `!!document.querySelector("#plan [data-plan-form] textarea")`) || p.srv.requests("GET /t/RAC-1") != n {
		t.Fatal("the refresh closed the open editor")
	}
}
