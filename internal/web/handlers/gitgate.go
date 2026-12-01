package handlers

import (
	"net/http"
)

// MaxGitBatches is how many git-links and ticket-commits batches run at
// once, server-wide (VAQ-276). Each opens the repo and runs a few git
// commands, so ten open tabs on a big repo would otherwise run ten at once.
const MaxGitBatches = 4

// GitGate bounds the git work of the routes a ticket page asks for after it
// loads: GET /p/{key}/git-links, the ticket's commits fragment and its API
// twin. A batch that can't start at once is refused, never queued: the page
// shows plain text and tries again at its next load. A nil gate lets
// everything through.
type GitGate struct{ slots chan struct{} }

// NewGitGate allows n batches at a time.
func NewGitGate(n int) *GitGate { return &GitGate{slots: make(chan struct{}, n)} }

// try takes a slot, or reports that none is free. The caller calls release
// once, when it has finished with git.
func (g *GitGate) try() (release func(), ok bool) {
	if g == nil {
		return func() {}, true
	}
	select {
	case g.slots <- struct{}{}:
		return func() { <-g.slots }, true
	default:
		return nil, false
	}
}

// busyRetry is Retry-After's seconds for a refused batch.
const busyRetry = "2"

// refuseBusy is the answer to a refused batch: 503 with Retry-After.
func refuseBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", busyRetry)
	w.Header().Set("Cache-Control", "no-store")
}

// gitBusyAPI is the API's message for a refused commits request.
const gitBusyAPI = "Too many repository reads at once. Try again in a couple of seconds."

// gitBusyNote is the commits section's text for a refused batch.
const gitBusyNote = "The repository is busy. Reload to read the commits."
