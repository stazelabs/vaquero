// Package e2e drives the real pages in a headless Chrome, with real key
// presses and mouse events. The tests are behind the e2e build tag
// (make e2e), boot webtest's server (a fixed clock, core to arrange
// state), and skip when no Chrome or Chromium is installed, unless
// VQ_E2E_REQUIRE_CHROME is set (the gate workflow sets it). They wait on
// the page's own state, never on a timer. make e2e (scripts/e2e.sh) builds
// them once and runs them in E2E_SHARDS processes at once, each with its own
// Chrome; a test must never depend on another having run.
//
// The editor tests run at 1280 px light through eachSize, or at 375, 640,
// 768 and 1280 px in both schemes through eachLayout when their point is
// layout or theme; VQ_E2E_ALL_SIZES=1 runs every eachSize test at all
// eight as well, and the gate workflow sets it (VAQ-317).
//
// The harness (harness_test.go) runs one browser per test run and a fresh
// browser context, with its own temp profile, per test. open sets the true
// viewport through Emulation.setDeviceMetricsOverride and scheme the
// colour scheme. Never check a phone width with --window-size: headless
// Chrome lays out at no less than 500 px. key sends one keyDown carrying
// the text, so a handler's preventDefault keeps it out of a field
// (chromedp.KeyEvent's separate char event can't be stopped that way).
// Board drags are mouse events (drag_test.go's grab, moveTo, release), as
// Sortable's pointer fallback needs.
//
// Waits are until (a page condition, 10 s), reloaded (a navigation the
// page starts), toggled (a details element's toggle event, which comes a
// task after the change) and the confirm dialog's close event. record puts
// one recorder per env around the router (webtest's Wrap): it counts
// requests, can answer some with a 500, waits for requests the page sends
// itself (waitRequests) and holds matching ones until release (holdWhen),
// for races. Uncaught exceptions and CSP refusals fail the test, and no
// page may be wider than 375 px at 375 px.
//
// page.click waits a frame before it presses, so a click never lands
// mid-layout.
package e2e
