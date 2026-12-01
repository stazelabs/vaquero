package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/stazelabs/vaquero/internal/web/templates"
)

// streamPing is how long the stream stays silent before a keep-alive comment.
var streamPing = 25 * time.Second

// streamSessionsTick is how often the stream sends "event: sessions" while
// any session is live: a session that goes quiet writes nothing, so without
// it the quiet state and the ages never redraw.
var streamSessionsTick = 60 * time.Second

// streamSignInCheck is how often a hosted-mode stream re-checks its sign-in.
var streamSignInCheck = 30 * time.Second

// Stream is GET /events/stream: server-sent events announcing that the
// tracker changed. Every Deps.StreamPoll it reads the newest event sequence
// number and, when it rose, sends "event: change" with the sequence as its
// id. Pages refresh their content on it. A change to the agent sessions
// that wrote no event (a touch that changed what a session waits on or is
// doing: SessionsMark moved) sends "event: sessions" without an id (run Y,
// ruling Y-R4), which only a page showing sessions follows, so the other
// live parts don't refetch on every agent turn; an event that moved
// SessionsMark too (a start, an end) sends both. While any session is live
// it also sends "sessions" every streamSessionsTick, so a session gone quiet
// and the ages redraw though nothing was written. When a new MCP call was logged it
// sends "event: mcp", which only the MCP activity page follows.
//
// A stream starts from the sequence its client last saw: the Last-Event-ID
// header (a browser reconnecting, after a restart say), else ?since= (the
// sequence the page was rendered at, data-event-seq), else now. If the
// newest sequence differs from it, a change is announced at once, so
// nothing made between a render and its stream, or while the server was
// down, goes unannounced; otherwise only the id is sent, so the browser's
// next reconnect starts from it.
//
// In hosted mode the stream asks every streamSignInCheck whether its browser
// is still signed in and ends when it is not (VAQ-307); the page's next
// request meets the sign-in gate.
//
// The stream clears the server's read and write deadlines so it can stay
// open, and ends when the request does or the server shuts down.
func Stream(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		last, err := d.R.MaxEventSeq(ctx)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		seen, known := streamSince(r)
		lastCall, err := d.R.NewestMCPCall(ctx)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		lastMark, err := d.R.SessionsMark(ctx)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		if known && seen != last {
			_, err = fmt.Fprintf(w, "id: %d\nevent: change\ndata: %d\n\n", last, last)
		} else {
			_, err = fmt.Fprintf(w, "id: %d\n\n", last)
		}
		if err != nil || rc.Flush() != nil {
			return
		}
		poll := d.StreamPoll
		if poll <= 0 {
			poll = time.Second
		}
		tick := time.NewTicker(poll)
		defer tick.Stop()
		minute := time.NewTicker(streamSessionsTick)
		defer minute.Stop()
		quiet := time.Duration(0)
		var signInTick <-chan time.Time
		if d.SignIn != nil {
			t := time.NewTicker(streamSignInCheck)
			defer t.Stop()
			signInTick = t.C
		}
		for {
			due := false
			select {
			case <-signInTick:
				if !signInStillHolds(d, r) {
					return
				}
				continue
			case <-ctx.Done():
				return
			case <-d.Shutdown:
				return
			case <-tick.C:
			case <-minute.C:
				due = true
			}
			seq, err := d.R.MaxEventSeq(ctx)
			if err != nil {
				return
			}
			call, err := d.R.NewestMCPCall(ctx)
			if err != nil {
				return
			}
			mark, err := d.R.SessionsMark(ctx)
			if err != nil {
				return
			}
			if due {
				// The minute's tick, only while a session is live.
				live, err := d.R.CountLiveSessions(ctx)
				if err != nil {
					return
				}
				due = live > 0
			}
			switch {
			case seq > last:
				sessions := mark != lastMark || due
				last, lastMark, quiet = seq, mark, 0
				_, err = fmt.Fprintf(w, "id: %d\nevent: change\ndata: %d\n\n", seq, seq)
				// An event that also changed the sessions (a start, an
				// end) is announced as both, so a page with no Now
				// group yet puts one in (VAQ-233).
				if err == nil && sessions {
					_, err = fmt.Fprint(w, "event: sessions\ndata: 1\n\n")
				}
				if err == nil && call > lastCall {
					lastCall = call
					_, err = fmt.Fprint(w, "event: mcp\ndata: 1\n\n")
				}
			case mark != lastMark || due:
				// A session changed without an event (a touch that changed
				// what it waits on or does), or the minute passed with one
				// live: its own event with no id, since the sequence didn't
				// move.
				lastMark, quiet = mark, 0
				_, err = fmt.Fprint(w, "event: sessions\ndata: 1\n\n")
				if err == nil && call > lastCall {
					lastCall = call
					_, err = fmt.Fprint(w, "event: mcp\ndata: 1\n\n")
				}
			case call > lastCall:
				lastCall, quiet = call, 0
				_, err = fmt.Fprint(w, "event: mcp\ndata: 1\n\n")
			case quiet+poll >= streamPing:
				quiet = 0
				_, err = fmt.Fprint(w, ": ping\n\n")
			default:
				quiet += poll
				continue
			}
			if err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

// streamSince is the event sequence the client last saw: Last-Event-ID,
// else ?since=. known is false when it sent neither (or nonsense).
func streamSince(r *http.Request) (seq int64, known bool) {
	for _, v := range []string{r.Header.Get("Last-Event-ID"), r.URL.Query().Get("since")} {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			return n, true
		}
	}
	return 0, false
}

// PageSeq records the newest event sequence before a page handler reads
// anything (templates.WithEventSeq), so the page's live stream can catch up
// on changes made after this point. It acts on GET and HEAD requests that
// render a whole page; htmx requests swap parts of a page that already has
// it. FormSeq is the same for a POST whose refusal re-renders its page.
func PageSeq(d Deps) func(http.Handler) http.Handler {
	return withSeq(d, func(r *http.Request) bool { return r.Method == http.MethodGet || r.Method == http.MethodHead })
}

// FormSeq is PageSeq for a form POST that may answer with a page (a 422,
// or the new-token page), read lazily: a POST that redirects never reads it,
// and one that re-renders reads it when invalidOrError is about to re-read
// the page (templates.LoadEventSeq), or else when the page renders.
func FormSeq(d Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.Header.Get("HX-Request") != "true" {
				ctx := r.Context()
				// The request's context, not one detached from it: the read
				// happens while the handler still runs.
				r = r.WithContext(templates.WithEventSeqFunc(ctx, func() (int64, bool) {
					seq, err := readEventSeq(ctx, d)
					return seq, err == nil
				}))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// readEventSeq reads the newest event sequence; a test counts the reads.
var readEventSeq = func(ctx context.Context, d Deps) (int64, error) { return d.R.MaxEventSeq(ctx) }

func withSeq(d Deps, applies func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A hosted-mode page shown signed out (the licences) renders
			// nothing from the sequence and has no stream (VAQ-307).
			signedOut := templates.SignInOn(r.Context()) && !templates.SignedIn(r.Context())
			if !signedOut && applies(r) && r.Header.Get("HX-Request") != "true" {
				// A page reads it first, before anything it shows.
				if seq, err := readEventSeq(r.Context(), d); err == nil {
					r = r.WithContext(templates.WithEventSeq(r.Context(), seq))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
