package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/client"
)

// fakeWait is a server whose GET /api/v1/wait answers come from answer,
// called with the request number (from 0) and the request; it records
// every query.
func fakeWait(t *testing.T, answer func(n int, w http.ResponseWriter, r *http.Request)) (queries func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/wait" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		n := len(seen)
		seen = append(seen, r.URL.RawQuery)
		mu.Unlock()
		answer(n, w, r)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	cfg := client.Config{Profiles: []client.Profile{{Name: "fake", URL: srv.URL, Token: "vq_x"}}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VAQUERO_SERVER", "fake")
	t.Setenv("VAQUERO_PROFILE", "")
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func writeWait(w http.ResponseWriter, a api.WaitAnswer) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(a)
}

const waitID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func answered(state string, held bool) api.Decision {
	d := api.Decision{ID: waitID, Kind: "approval", Subject: "plan", State: state, Held: held}
	if state == "answered" {
		d.Answer, d.AnsweredBy, d.RelayedBy, d.Words, d.Note = "Approve", "Owner", "builder", "Looks right.", "Go ahead."
	}
	return d
}

// The CLI repeats the request until done, carrying for_me's since
// forward, and prints the answer.
func TestCLIWaitRepeatsUntilDone(t *testing.T) {
	queries := fakeWait(t, func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			writeWait(w, api.WaitAnswer{Seq: 7, Decisions: []api.Decision{answered("open", false)}, Note: "Still open; call wait again."})
			return
		}
		writeWait(w, api.WaitAnswer{Done: true, Seq: 9, Decisions: []api.Decision{answered("answered", true)},
			Tickets: []api.WaitTicket{{Key: "VAQ-1", Ready: true}}})
	})
	code, out, errOut := cli(t, "wait", waitID, "--ready", "VAQ-1", "--for-me")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	want := waitID + " approval (plan): Approve (held) by Owner relayed by builder: \"Looks right.\"\n  Note: Go ahead.\nVAQ-1 is ready.\n"
	if out != want {
		t.Fatalf("out %q, want %q", out, want)
	}
	q := queries()
	if len(q) != 2 || strings.Contains(q[0], "since=") || !strings.Contains(q[1], "since=7") ||
		!strings.Contains(q[0], "decision="+waitID) || !strings.Contains(q[0], "ready=VAQ-1") || !strings.Contains(q[0], "for_me=1") || !strings.Contains(q[0], "timeout=50") {
		t.Fatalf("queries %q", q)
	}
	// --json prints the final answer.
	code, out, _ = cli(t, "wait", waitID, "--json")
	var a api.WaitAnswer
	if code != 0 || json.Unmarshal([]byte(out), &a) != nil || !a.Done || a.Seq != 9 {
		t.Fatalf("%d %q", code, out)
	}
}

// Run Y final review: a refusal mid-wait (the decision deleted with its
// project) exits 1 with the server's message, and isn't retried.
func TestCLIWaitRefusalExits1WithTheMessage(t *testing.T) {
	queries := fakeWait(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 0 {
			writeWait(w, api.WaitAnswer{Seq: 7, Decisions: []api.Decision{answered("open", false)}, Note: "Still open; call wait again."})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"No decision ` + waitID + `."}}`))
	})
	code, out, errOut := cli(t, "wait", waitID)
	if code != 1 || out != "" || !strings.Contains(errOut, "No decision "+waitID+".") || len(queries()) != 2 {
		t.Fatalf("%d %q %q %d", code, out, errOut, len(queries()))
	}
}

// A withdrawn decision exits 5, even when the answer is done.
func TestCLIWaitWithdrawnExits5(t *testing.T) {
	fakeWait(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		writeWait(w, api.WaitAnswer{Done: true, Decisions: []api.Decision{answered("withdrawn", false)}})
	})
	code, out, _ := cli(t, "wait", waitID)
	if code != 5 || out != waitID+" approval (plan): withdrawn\n" {
		t.Fatalf("%d %q", code, out)
	}
}

// --timeout exits 4, asking the server to hold no longer than is left.
func TestCLIWaitTimeoutExits4(t *testing.T) {
	queries := fakeWait(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		writeWait(w, api.WaitAnswer{Decisions: []api.Decision{answered("open", false)}, Note: "Still open; call wait again."})
	})
	start := time.Now()
	code, _, errOut := cli(t, "wait", waitID, "--timeout", "300ms")
	if code != 4 || !strings.Contains(errOut, "Still waiting after 300ms.") || time.Since(start) > 5*time.Second {
		t.Fatalf("%d %q", code, errOut)
	}
	if q := queries(); len(q) == 0 || !strings.Contains(q[0], "timeout=1") {
		t.Fatalf("queries %q", q)
	}
}

// A server that goes away mid-wait (a restart) is retried; the retry's
// answer ends the wait.
func TestCLIWaitRetriesAfterARestart(t *testing.T) {
	quickRetries(t, 10*time.Second)
	queries := fakeWait(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 0 {
			// The server dies under the held request.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		writeWait(w, api.WaitAnswer{Done: true, Decisions: []api.Decision{answered("answered", false)}})
	})
	code, out, errOut := cli(t, "wait", waitID)
	if code != 0 || !strings.Contains(out, ": Approve by Owner") || len(queries()) != 2 {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
}

// A server that stays unreachable exits 1 once the retries run out.
func TestCLIWaitUnreachableExits1(t *testing.T) {
	quickRetries(t, 50*time.Millisecond)
	queries := fakeWait(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	})
	start := time.Now()
	code, _, errOut := cli(t, "wait", waitID)
	if code != 1 || !strings.Contains(errOut, "can't reach") || len(queries()) < 2 || time.Since(start) < 50*time.Millisecond {
		t.Fatalf("%d %q %d", code, errOut, len(queries()))
	}
}

// quickRetries shortens the backoff to 1 ms and the reach budget to
// budget for one test.
func quickRetries(t *testing.T, budget time.Duration) {
	t.Helper()
	oldBackoff, oldBudget, oldRestart := waitBackoff, waitReachBudget, waitRestart
	waitBackoff, waitReachBudget = []time.Duration{time.Millisecond}, budget
	t.Cleanup(func() { waitBackoff, waitReachBudget, waitRestart = oldBackoff, oldBudget, oldRestart })
}

// downUntil is a fake wait server that drops every request while up is
// false, then answers done.
func downUntil(t *testing.T, up *atomic.Bool) func() []string {
	return fakeWait(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		if !up.Load() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
			return
		}
		writeWait(w, api.WaitAnswer{Done: true, Decisions: []api.Decision{answered("answered", false)}})
	})
}

// A start of the local server that fails (the old one still draining, say)
// is retried with the backoff; once one works, the wait goes on to its
// answer.
func TestCLIWaitRetriesAFailedStart(t *testing.T) {
	quickRetries(t, 10*time.Second)
	var up atomic.Bool
	downUntil(t, &up)
	var starts atomic.Int32
	waitRestart = func(context.Context) (string, error) {
		if starts.Add(1) < 3 {
			return "", errors.New("vaquero stopped while starting")
		}
		up.Store(true)
		return "vq_new", nil
	}
	code, out, errOut := cli(t, "wait", waitID)
	if code != 0 || !strings.Contains(out, ": Approve by Owner") || starts.Load() != 3 {
		t.Fatalf("%d %q %q, %d starts", code, out, errOut, starts.Load())
	}
}

// A start that always fails exits 1 once the reach budget is spent, with
// the start's own error.
func TestCLIWaitGivesUpWhenStartsKeepFailing(t *testing.T) {
	quickRetries(t, 100*time.Millisecond)
	var up atomic.Bool
	downUntil(t, &up)
	var starts atomic.Int32
	waitRestart = func(context.Context) (string, error) {
		starts.Add(1)
		return "", errors.New("vaquero stopped while starting")
	}
	start := time.Now()
	code, _, errOut := cli(t, "wait", waitID)
	if code != 1 || !strings.Contains(errOut, "vaquero stopped while starting") || starts.Load() < 2 ||
		time.Since(start) < 100*time.Millisecond || time.Since(start) > 5*time.Second {
		t.Fatalf("%d %q, %d starts after %v", code, errOut, starts.Load(), time.Since(start))
	}
}

// --timeout ends a request the server still holds, on time: the hold is
// asked in whole seconds, the client stops at --timeout itself.
func TestCLIWaitTimeoutCutsTheHold(t *testing.T) {
	fakeWait(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		writeWait(w, api.WaitAnswer{Decisions: []api.Decision{answered("open", false)}})
	})
	start := time.Now()
	code, _, errOut := cli(t, "wait", waitID, "--timeout", "300ms")
	if code != 4 || !strings.Contains(errOut, "Still waiting after 300ms.") || time.Since(start) > 900*time.Millisecond {
		t.Fatalf("%d %q after %v", code, errOut, time.Since(start))
	}
}

func TestCLIWaitUsage(t *testing.T) {
	fakeWait(t, func(int, http.ResponseWriter, *http.Request) {})
	for _, args := range [][]string{{"wait"}, {"wait", waitID, "--timeout", "-1s"}, {"wait", "--timeout", "soon", waitID}} {
		if code, _, errOut := cli(t, args...); code != 2 || !strings.Contains(errOut, "usage") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
}

// Against the real server: an answer given while vaquero wait runs ends
// it with exit 0; a withdrawal with exit 5; a refusal (an unknown id)
// exits 1.
func TestCLIWaitLive(t *testing.T) {
	cliEnv(t)
	id := strings.TrimSpace(mustCLI(t, "decision", "ask", "VAQ", "Which way?", "--option", "Left", "--option", "Right", "--agent", "claude"))
	type result struct {
		code     int
		out, err string
	}
	done := make(chan result, 1)
	go func() {
		var o, eb bytes.Buffer
		code := run([]string{"wait", id, "--agent", "claude"}, &o, &eb)
		done <- result{code, o.String(), eb.String()}
	}()
	if code, _, errOut := cli(t, "decision", "answer", id, "Left", "--note", "Simpler."); code != 0 {
		t.Fatalf("answer: %s", errOut)
	}
	select {
	case r := <-done:
		if r.code != 0 || r.out != id+" question: Left by Owner\n  Note: Simpler.\n" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("wait never ended")
	}
	id = strings.TrimSpace(mustCLI(t, "decision", "ask", "VAQ", "Still needed?", "--agent", "claude"))
	mustCLI(t, "decision", "withdraw", id, "--agent", "claude")
	if code, out, _ := cli(t, "wait", id); code != 5 || !strings.Contains(out, "withdrawn") {
		t.Fatalf("%d %q", code, out)
	}
	if code, _, errOut := cli(t, "wait", waitID); code != 1 || !strings.Contains(errOut, "No decision") {
		t.Fatalf("%d %q", code, errOut)
	}
}
