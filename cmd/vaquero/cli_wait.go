package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/client"
)

func init() { cliCommands["wait"] = cmdWait }

// The exit codes only vaquero wait gives (ruling Y-R6).
const (
	exitTimedOut  = 4 // --timeout passed first
	exitWithdrawn = 5 // a named decision was withdrawn
)

// waitHold is the most one wait request asks the server to hold, in
// seconds (the server's own limit); waitSlack is how much longer the
// request may take before the client gives up on it.
const (
	waitHold  = 50
	waitSlack = 15 * time.Second
)

// waitBackoff is how long vaquero wait waits before each retry after the
// server couldn't be reached or started: 1, 2, 4, then 5 s each time
// after. Tests shorten it.
var waitBackoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second}

// waitReachBudget is how long the server may stay unreachable, counted from
// the first failure in a row, before vaquero wait gives up (exit 1); a
// --timeout that comes sooner ends it then. Tests shorten it.
var waitReachBudget = 60 * time.Second

// waitRestart, when set, stands in for the local profile's restartLocal
// (start the server again, and read its token), so tests can make it fail.
var waitRestart func(ctx context.Context) (string, error)

// cmdWait waits until every named decision is answered (held or not) or
// withdrawn, the --ready ticket is ready, and with --for-me one of the
// caller's decisions changed, repeating GET /api/v1/wait (run Y, VAQ-231,
// rulings Y-R5 and Y-R6). Each request holds up to 50 s on its own
// http.Client, so the default 30 s cut never applies; a server that can't
// be reached is started again (the local one) and retried, backing off,
// for up to waitReachBudget. Exit 0 when done, 4 when --timeout passed, 5
// when a named decision was withdrawn (checked first), 1 when the server
// stays unreachable or refuses the wait (a decision deleted with its
// project, say), printing the server's message.
func cmdWait(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	const usage = "vaquero wait [DECISION...] [--ready TICKET] [--for-me] [--timeout D]"
	c := newCmd(stdout, stderr, usage)
	ready := c.fs.String("ready", "", "wait until this ticket is ready")
	forMe := c.fs.Bool("for-me", false, "wait until a decision you asked is answered, withdrawn or resumed")
	timeout := c.fs.Duration("timeout", 0, "give up after this long (exit 4), such as 30m; none by default")
	ids, err := c.parse(args, 0, waitMaxDecisions)
	if err == nil && len(ids) == 0 && *ready == "" && !*forMe {
		err = usageError{usage: usage, hint: "Say what to wait for: decision ids, --ready or --for-me."}
	}
	if err == nil && *timeout < 0 {
		err = usageError{usage: usage, hint: "--timeout can't be negative."}
	}
	if err := c.connectOnce(ctx, err); err != nil {
		return c.finish(err)
	}
	var deadline time.Time
	wctx := ctx
	if *timeout > 0 {
		deadline = time.Now().Add(*timeout)
		var cancel context.CancelFunc
		wctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	restart := c.restartLocal
	if waitRestart != nil {
		restart = waitRestart
	}
	since := int64(-1)
	var last *api.WaitAnswer
	// failing is when the server first couldn't be reached, in this run of
	// failures (zero while it answers); lastErr is the latest failure.
	var failing time.Time
	var lastErr error
	failures := 0
	// gaveUp ends the wait once --timeout passes or the server can't be
	// reached: exit 1 while it is failing, else exit 4.
	gaveUp := func() int {
		if ctx.Err() != nil {
			return c.finish(ctx.Err())
		}
		if !failing.IsZero() {
			return c.finish(lastErr)
		}
		return c.timedOut(last, *timeout)
	}
	for {
		hold := waitHold * time.Second
		if !deadline.IsZero() {
			left := time.Until(deadline)
			if left <= 0 {
				return gaveUp()
			}
			hold = min(hold, left)
		}
		// The server takes whole seconds; the context ends the request at
		// --timeout itself.
		secs := max(1, int((hold+time.Second-1)/time.Second))
		q := url.Values{"timeout": {strconv.Itoa(secs)}}
		for _, id := range ids {
			q.Add("decision", id)
		}
		if *ready != "" {
			q.Set("ready", *ready)
		}
		if *forMe {
			q.Set("for_me", "1")
			if since >= 0 {
				q.Set("since", strconv.FormatInt(since, 10))
			}
		}
		c.client.HTTP = &http.Client{Timeout: time.Duration(secs)*time.Second + waitSlack}
		var ans api.WaitAnswer
		err := c.call(wctx, "GET", "/api/v1/wait?"+q.Encode(), nil, &ans)
		if err != nil {
			if wctx.Err() != nil {
				return gaveUp()
			}
			if _, ok := errors.AsType[*client.Error](err); ok {
				return c.finish(err)
			}
			// Not reached: start the local server again and retry, backing
			// off, until the reach budget is spent. A start that fails (the
			// old server still draining, say) is one more failure.
			if failing.IsZero() {
				failing = time.Now()
			}
			lastErr = err
			for {
				if time.Since(failing) >= waitReachBudget {
					return c.finish(lastErr)
				}
				select {
				case <-wctx.Done():
					return gaveUp()
				case <-time.After(waitBackoff[min(failures, len(waitBackoff)-1)]):
				}
				failures++
				if restart == nil {
					break
				}
				tok, rerr := restart(wctx)
				if rerr == nil {
					c.client.Token = tok
					break
				}
				if wctx.Err() != nil {
					return gaveUp()
				}
				lastErr = rerr
			}
			continue
		}
		failing, failures = time.Time{}, 0
		last = &ans
		since = ans.Seq
		for _, d := range ans.Decisions {
			if d.State == "withdrawn" {
				c.printWait(ans)
				return exitWithdrawn
			}
		}
		if ans.Done {
			c.printWait(ans)
			return exitOK
		}
	}
}

// waitMaxDecisions is how many decisions one wait names at most.
const waitMaxDecisions = 20

// connectOnce connects unless err is already set, and returns either.
func (c *cmd) connectOnce(ctx context.Context, err error) error {
	if err != nil {
		return err
	}
	return c.connect(ctx)
}

// timedOut ends a wait whose --timeout passed: the last answer with
// --json, and what is still open on standard error.
func (c *cmd) timedOut(last *api.WaitAnswer, after time.Duration) int {
	if last != nil && c.jsonOut {
		c.emit(*last, func() {})
	}
	fmt.Fprintf(c.stderr, "Still waiting after %s.\n", after)
	return exitTimedOut
}

// printWait prints a wait's last answer: JSON with --json; else each named
// decision, the ready ticket and, for --for-me, each changed decision.
func (c *cmd) printWait(ans api.WaitAnswer) {
	c.emit(ans, func() {
		for _, d := range ans.Decisions {
			printWaitDecision(c.stdout, d)
		}
		for _, t := range ans.Tickets {
			if t.Ready {
				fmt.Fprintf(c.stdout, "%s is ready.\n", t.Key)
			}
		}
		for _, d := range ans.Changed {
			printWaitDecision(c.stdout, d)
		}
	})
}

// printWaitDecision is one decision's outcome on a line: its id and kind,
// then the answer, whether it is held, who answered, and who relayed it
// with the owner's words; a note on a line of its own.
func printWaitDecision(w io.Writer, d api.Decision) {
	switch d.State {
	case "withdrawn":
		fmt.Fprintf(w, "%s %s: withdrawn\n", d.ID, kindWords(d))
		return
	case "open":
		fmt.Fprintf(w, "%s %s: still open\n", d.ID, kindWords(d))
		return
	}
	line := d.ID + " " + kindWords(d) + ": " + d.Answer
	if d.Held {
		line += " (held)"
	}
	if d.AnsweredBy != "" {
		line += " by " + d.AnsweredBy
	}
	if d.RelayedBy != "" {
		line += " relayed by " + d.RelayedBy + ": " + strconv.Quote(d.Words)
	}
	fmt.Fprintln(w, line)
	if d.Note != "" {
		fmt.Fprintf(w, "  Note: %s\n", d.Note)
	}
}
