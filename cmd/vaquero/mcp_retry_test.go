package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const createCommentCall = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"create_comment","arguments":{}}}`

func testBridge(url string, timeout time.Duration, out *bytes.Buffer) *mcpBridge {
	return &mcpBridge{
		url: url, token: "vq_x",
		http: &http.Client{Timeout: timeout}, out: out, log: io.Discard,
		harnessSeen: make(chan struct{}, 1), poke: make(chan struct{}, 1),
	}
}

// VAQ-246: a call that timed out may have run, so it is never posted again
// and the local server is not restarted for it.
func TestMCPTimeoutIsNotRepeated(t *testing.T) {
	var posts atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	var out bytes.Buffer
	b := testBridge(srv.URL+"/mcp", 100*time.Millisecond, &out)
	var restarts atomic.Int32
	b.restart = func(context.Context) (string, error) { restarts.Add(1); return "vq_y", nil }
	b.forward(context.Background(), []byte(createCommentCall))
	if n := posts.Load(); n != 1 {
		t.Fatalf("the server saw %d posts", n)
	}
	if restarts.Load() != 0 {
		t.Fatal("restart was called")
	}
	as := answers(t, out.String())
	if len(as) != 1 || as[0].Error == nil || as[0].Error.Code != -32603 ||
		as[0].Error.Message != "Vaquero didn't answer in time; the call may have run. Check before calling it again." {
		t.Fatalf("answer %q", out.String())
	}
}

// VAQ-246: a refused connection never reached the server; the local server is
// started once and exactly one post goes to it.
func TestMCPRefusedRestartsOnce(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	var posts atomic.Int32
	var mu sync.Mutex
	var started *httptest.Server
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if started != nil {
			started.Close()
		}
	})
	var out bytes.Buffer
	b := testBridge("http://"+addr+"/mcp", 5*time.Second, &out)
	var restarts atomic.Int32
	b.restart = func(context.Context) (string, error) {
		restarts.Add(1)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return "", err
		}
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			posts.Add(1)
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":7,"result":{"from":"restarted"}}`)
		}))
		s.Listener.Close()
		s.Listener = l
		s.Start()
		mu.Lock()
		started = s
		mu.Unlock()
		return "vq_y", nil
	}
	b.forward(context.Background(), []byte(createCommentCall))
	if restarts.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("restarts %d, posts %d", restarts.Load(), posts.Load())
	}
	as := answers(t, out.String())
	if len(as) != 1 || as[0].Error != nil || !strings.Contains(string(as[0].Result), "restarted") {
		t.Fatalf("answer %q", out.String())
	}
}

// VAQ-247: with every request slot held, a notification is still read and
// forwarded.
func TestMCPCancelReadWhileFull(t *testing.T) {
	held := make(chan struct{}, mcpInFlight+1)
	cancelled := make(chan struct{}, 1)
	f := &fakeServer{hold: make(chan struct{})}
	f.onPost = func(body []byte) {
		switch {
		case bytes.Contains(body, []byte(`"name":"wait"`)):
			held <- struct{}{}
		case bytes.Contains(body, []byte(`notifications/cancelled`)):
			cancelled <- struct{}{}
		}
	}
	w, done, errOut := fakeBridge(t, f)
	for i := 1; i <= mcpInFlight; i++ {
		line := `{"jsonrpc":"2.0","id":` + string(rune('0'+i)) + `,"method":"tools/call","params":{"name":"wait","arguments":{}}}` + "\n"
		if _, err := io.WriteString(w, line); err != nil {
			t.Fatal(err)
		}
	}
	for range mcpInFlight {
		select {
		case <-held:
		case <-time.After(5 * time.Second):
			t.Fatal("the waits were not all held")
		}
	}
	// One more request waits for a slot; the cancel comes after it.
	more := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"wait","arguments":{}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}` + "\n"
	if _, err := io.WriteString(w, more); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the cancel never reached the server while the slots were held")
	}
	close(f.hold)
	w.Close()
	if code := <-done; code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
}
