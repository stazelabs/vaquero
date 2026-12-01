package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/units"
	"github.com/stazelabs/vaquero/internal/version"
)

func init() { cliCommands["mcp"] = cmdMCP }

// mcpLineMax is the longest JSON-RPC message the bridge reads.
const mcpLineMax = 4 << 20

// mcpInFlight is how many requests the bridge forwards at once.
const mcpInFlight = 8

// mcpPending is how many requests may be read and not yet running; only past
// it does the read loop wait, so a notification (a cancel) is read while every
// slot is busy (VAQ-247).
const mcpPending = 64

// cmdMCP is vaquero mcp: a stdio MCP server for clients that launch one,
// bridging to the server's /mcp. It connects like any command (starting
// the local server when needed) and checks the token, then reads one
// JSON-RPC message per line from standard input, posts it to /mcp with the
// token and agent name, and writes each answer as one line on standard
// output. Requests are forwarded concurrently, at most mcpInFlight at once
// (up to mcpPending more wait for a slot without stopping the reading),
// so one held call (wait) never holds up the next; each answer is written
// whole, one line at a time, in the order the answers come. initialize is
// answered before the next line is read, and notifications go one at a
// time, in their order. Standard output carries only JSON-RPC; every
// diagnostic goes to standard error. A line that isn't JSON, or a request
// the server refuses,
// gets a JSON-RPC error for its id; a notification gets no answer. The end
// of standard input ends it with exit 0.
//
// Each forwarded message carries provenance headers, recorded with every
// change it makes: Vaquero-Client (vaquero-mcp/{version}), Vaquero-Harness
// (initialize's clientInfo, "name/version", once seen) and Vaquero-Model
// (--model, else $VAQUERO_MODEL). A value missing is left out; it never
// fails a call.
//
// The bridge is the agent's session (run Y, ruling Y-R1): it registers one
// when initialize arrives (or sessionRegisterWait after starting, if none
// does) with the harness, the model, its parent's process id (the
// harness's; 0 when orphaned) and where the working directory sits in git,
// sends its id as Vaquero-Session on every /mcp post, touches it every
// sessionTouchEvery and after each call (registering again at once when
// the server no longer has it), and ends it when standard input ends,
// after a registration in flight then has finished. All of that runs beside the forwarding, never in its way: a
// session that can't be registered is tried again at the next touch, and
// the bridge works the same without one.
func cmdMCP(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	// The session keeper writes diagnostics beside the forwarding.
	stderr = &lockedWriter{w: stderr}
	c := newCmd(stdout, stderr, "vaquero mcp [--server NAME] [--agent NAME] [--model ID]")
	var model string
	c.fs.StringVar(&model, "model", "", "the model this session runs (default $VAQUERO_MODEL), recorded with each change")
	if _, err := c.parse(args, 0, 0); err != nil {
		return c.finish(err)
	}
	if model == "" {
		model = os.Getenv("VAQUERO_MODEL")
	}
	// Anything a command would print goes to stderr: stdout is the protocol's.
	c.stdout = stderr
	if err := c.connect(ctx); err != nil {
		return c.finish(err)
	}
	var me struct{ Actor struct{ Name, Kind string } }
	if err := c.call(ctx, "GET", "/api/v1/me", nil, &me); err != nil {
		return c.finish(err)
	}
	if ag := strings.TrimSpace(c.client.Agent); ag != "" && (me.Actor.Kind != "agent" || me.Actor.Name != ag) {
		fmt.Fprintln(stderr, "vaquero mcp: the agent name is ignored: this server's token isn't the local owner's")
	}
	fmt.Fprintf(stderr, "vaquero mcp: connected to %s as %s\n", c.client.BaseURL, me.Actor.Name)

	in := stdin
	if in == nil {
		in = os.Stdin
	}
	base := strings.TrimRight(c.client.BaseURL, "/")
	b := &mcpBridge{
		url: base + "/mcp", base: base, token: c.client.Token, agent: c.client.Agent,
		model: headerValue(model),
		http:  &http.Client{Timeout: 2 * time.Minute}, out: stdout, log: stderr, restart: c.restartLocal,
		harnessSeen: make(chan struct{}, 1), poke: make(chan struct{}, 1),
		repos: newBridgeRepos(),
	}
	kctx, stopKeeper := context.WithCancel(ctx)
	kept := make(chan struct{})
	go func() { defer close(kept); b.keepSession(kctx) }()
	defer func() {
		stopKeeper()
		<-kept
		b.endSession(ctx)
	}()
	rd := bufio.NewReaderSize(in, 64<<10)
	// Requests run beside each other, at most mcpInFlight at once;
	// notifications run one at a time, in order, on their own queue.
	var inFlight sync.WaitGroup
	slots := make(chan struct{}, mcpInFlight)
	pending := make(chan struct{}, mcpPending)
	notes := make(chan []byte, 64)
	notesDone := make(chan struct{})
	go func() {
		defer close(notesDone)
		for msg := range notes {
			b.forward(ctx, msg)
		}
	}()
	// drain waits for everything sent so far, so a message in flight when
	// input ends is answered before this returns.
	drain := func() {
		close(notes)
		<-notesDone
		inFlight.Wait()
	}
	for {
		line, tooLong, err := readMCPLine(rd)
		if tooLong {
			fmt.Fprintf(stderr, "vaquero mcp: a message over %d MB was skipped\n", mcpLineMax>>20)
			b.fail(nil, -32600, fmt.Sprintf("The message is too long: the limit is %d MB.", mcpLineMax>>20))
		} else if line = bytes.TrimSpace(line); len(line) > 0 {
			head, ok := mcpHeadOf(line)
			switch {
			case !ok:
				b.fail(nil, -32700, "Parse error: send one JSON-RPC message per line.")
			case head.Method == "initialize":
				// initialize comes first: nothing else goes until it is answered.
				b.forward(ctx, line)
			case line[0] == '{' && len(head.ID) == 0:
				notes <- line
			default:
				pending <- struct{}{}
				inFlight.Go(func() {
					slots <- struct{}{}
					<-pending
					defer func() { <-slots }()
					b.forward(ctx, line)
				})
			}
		}
		if err == io.EOF {
			drain()
			return exitOK
		}
		if err != nil {
			drain()
			fmt.Fprintf(stderr, "vaquero mcp: reading standard input: %v\n", err)
			return exitFail
		}
	}
}

// mcpHead is what the bridge reads of a message before forwarding it.
type mcpHead struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

// mcpHeadOf reads msg's id and method; ok is false for a line that isn't
// one JSON object or batch.
func mcpHeadOf(msg []byte) (mcpHead, bool) {
	var head mcpHead
	if msg[0] != '{' && msg[0] != '[' || !json.Valid(msg) {
		return head, false
	}
	if msg[0] == '{' && json.Unmarshal(msg, &head) != nil {
		return head, false
	}
	return head, true
}

// readMCPLine reads one line. A line over mcpLineMax is read to its end and
// dropped (tooLong), so the next one can be read. err is io.EOF when the
// input ended (line may still hold a last line with no newline).
func readMCPLine(rd *bufio.Reader) (line []byte, tooLong bool, err error) {
	for {
		part, perr := rd.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(part) > mcpLineMax {
				tooLong, line = true, nil
			} else {
				line = append(line, part...)
			}
		}
		if perr == bufio.ErrBufferFull {
			continue
		}
		return line, tooLong, perr
	}
}

// mcpBridge posts messages to /mcp and writes the answers.
type mcpBridge struct {
	url, agent string
	// base is the server's address, for the session calls.
	base string
	// model is --model or $VAQUERO_MODEL, sent as reported.
	model string
	// mu guards what the session keeper reads beside the forwarding.
	mu sync.Mutex
	// token is the bearer token (a restart of the local server may
	// replace it); harness is initialize's clientInfo ("name/version"),
	// once seen, sent as reported; session is the registered session's
	// id, "" until registered.
	token, harness, session string
	// harnessSeen fires once initialize arrived; poke after each call.
	harnessSeen, poke chan struct{}
	// called is set by each forwarded tools/call and taken by the next
	// touch, which then says the session was active (ruling Z-R8).
	called   atomic.Bool
	http     *http.Client
	out, log io.Writer
	// restart, for the local profile, starts the server again when it
	// stopped mid-session, and returns the token to use; restartMu lets
	// one forward at a time do it.
	restart   func(ctx context.Context) (string, error)
	restartMu sync.Mutex
	// restarts counts the restarts, under mu.
	restarts int
	// outMu keeps each answer line whole on out.
	outMu sync.Mutex
	// repos reads the bridge's place in git, made once (nil: no git).
	repos *gitread.Repos
}

// write sends one answer line, whole.
func (b *mcpBridge) write(line []byte) {
	b.outMu.Lock()
	defer b.outMu.Unlock()
	_, _ = b.out.Write(line)
}

// forward sends one message and writes its answer, if it has one. It runs
// beside other forwards: everything it shares is behind a lock.
func (b *mcpBridge) forward(ctx context.Context, msg []byte) {
	head, ok := mcpHeadOf(msg)
	if !ok {
		b.fail(nil, -32700, "Parse error: send one JSON-RPC message per line.")
		return
	}
	if head.Method == "initialize" {
		b.noteClientInfo(msg)
	}
	// A notification (a message with no id) never gets an answer.
	quiet := msg[0] == '{' && len(head.ID) == 0
	reply := func(line []byte) {
		if !quiet {
			b.write(line)
		}
	}
	fail := func(code int, message string) { reply(rpcError(head.ID, code, message)) }
	defer b.pokeSession()
	if head.Method == "tools/call" {
		// Deferred after the poke, so it runs first: the touch the poke
		// asks for sees it.
		defer b.called.Store(true)
	}
	gen := b.generation()
	res, err := b.post(ctx, msg)
	if err != nil && b.restart != nil && dialFailed(err) {
		// Never connected, so nothing ran: the local server may have
		// stopped. Start it once and post once more (VAQ-246).
		res, err = b.restartAndPost(ctx, msg, err, gen)
	}
	if err != nil {
		fmt.Fprintf(b.log, "vaquero mcp: %v\n", err)
		if dialFailed(err) {
			fail(-32603, "Vaquero couldn't be reached.")
		} else {
			// The request may have reached the server and run: never post it
			// again, whatever the method.
			fail(-32603, "Vaquero didn't answer in time; the call may have run. Check before calling it again.")
		}
		return
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, mcpLineMax))
	if err != nil {
		fail(-32603, "The answer couldn't be read.")
		return
	}
	body = bytes.TrimSpace(body)
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if len(body) == 0 {
			return // a notification's 202
		}
		var line bytes.Buffer
		if json.Compact(&line, body) != nil {
			fail(-32603, "The server's answer wasn't JSON.")
			return
		}
		line.WriteByte('\n')
		reply(line.Bytes())
		return
	}
	// A refusal: the API's envelope, or the SDK's plain text.
	msgText := strings.TrimSpace(string(body))
	var env struct{ Error struct{ Message string } }
	if json.Unmarshal(body, &env) == nil && env.Error.Message != "" {
		msgText = env.Error.Message
	}
	if msgText == "" {
		msgText = fmt.Sprintf("The server answered %d %s.", res.StatusCode, http.StatusText(res.StatusCode))
	}
	fmt.Fprintf(b.log, "vaquero mcp: %s\n", msgText)
	fail(-32600, msgText)
}

// errNotSent marks a failure before any post was made (the restart failed).
var errNotSent = errors.New("not sent")

// dialFailed reports whether err means the request never connected (the
// connection was refused or the host unreachable), so the server cannot have
// seen it. Anything else, a timeout or a reset after the request was written,
// may have run.
func dialFailed(err error) bool {
	if errors.Is(err, errNotSent) {
		return true
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// generation counts the restarts so far.
func (b *mcpBridge) generation() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.restarts
}

// restartAndPost starts the local server again after a post that never
// connected (failed), then posts msg once. One forward restarts at a time; one
// that waited for another's restart (a restart happened since gen) doesn't
// start the server again, it just posts.
func (b *mcpBridge) restartAndPost(ctx context.Context, msg []byte, failed error, gen int) (*http.Response, error) {
	b.restartMu.Lock()
	defer b.restartMu.Unlock()
	if b.generation() == gen {
		fmt.Fprintf(b.log, "vaquero mcp: %v; starting the local server\n", failed)
		tok, err := b.restart(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errNotSent, err)
		}
		b.mu.Lock()
		b.token = tok
		b.restarts++
		b.mu.Unlock()
	}
	return b.post(ctx, msg)
}

// post sends msg to /mcp.
func (b *mcpBridge) post(ctx context.Context, msg []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(msg))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	b.headers(req)
	b.mu.Lock()
	if b.session != "" {
		req.Header.Set("Vaquero-Session", b.session)
	}
	b.mu.Unlock()
	return b.http.Do(req)
}

// headers sets what every request of the bridge's carries: the token, the
// client, and the agent, harness and model when known.
func (b *mcpBridge) headers(req *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	req.Header.Set("Authorization", "Bearer "+b.token)
	req.Header.Set("Vaquero-Client", "vaquero-mcp/"+version.Version)
	if b.agent != "" {
		req.Header.Set("Vaquero-Agent", b.agent)
	}
	if b.harness != "" {
		req.Header.Set("Vaquero-Harness", b.harness)
	}
	if b.model != "" {
		req.Header.Set("Vaquero-Model", b.model)
	}
}

// noteClientInfo remembers initialize's clientInfo as the harness, "name/
// version" (the name alone without a version). A message without one
// leaves the harness as it was.
func (b *mcpBridge) noteClientInfo(msg []byte) {
	var init struct {
		Params struct {
			ClientInfo struct{ Name, Version string } `json:"clientInfo"`
		} `json:"params"`
	}
	if json.Unmarshal(msg, &init) != nil {
		return
	}
	name := strings.TrimSpace(init.Params.ClientInfo.Name)
	if name == "" {
		return
	}
	if v := strings.TrimSpace(init.Params.ClientInfo.Version); v != "" {
		name += "/" + v
	}
	b.mu.Lock()
	b.harness = headerValue(name)
	b.mu.Unlock()
	select {
	case b.harnessSeen <- struct{}{}:
	default:
	}
}

// headerValue is s fit to send as a header: control characters dropped,
// spaces trimmed, cut to the characters the server keeps.
func headerValue(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	return units.Clip(strings.TrimSpace(s), core.MaxOriginField)
}

// fail writes a JSON-RPC error for id (null when it is unknown, as for a
// line that isn't JSON or a batch).
func (b *mcpBridge) fail(id json.RawMessage, code int, message string) {
	b.write(rpcError(id, code, message))
}

// rpcError is a JSON-RPC error line for id (null when unknown).
func rpcError(id json.RawMessage, code int, message string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	line, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id,
		"error": map[string]any{"code": code, "message": message},
	})
	return append(line, '\n')
}

// lockedWriter serialises writes from the forwarding and the keeper.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Session timing (run Y); tests shorten them.
var (
	// sessionTouchEvery is how often the bridge touches its session, well
	// inside core.SessionLapse.
	sessionTouchEvery = 30 * time.Second
	// sessionRegisterWait is how long the bridge waits for initialize (for
	// the harness's name) before registering without it.
	sessionRegisterWait = 2 * time.Second
	// sessionCallWait bounds each session call, and the end at exit.
	sessionCallWait = 2 * time.Second
)

// pokeSession asks the keeper for a touch after a call, never waiting.
func (b *mcpBridge) pokeSession() {
	select {
	case b.poke <- struct{}{}:
	default:
	}
}

// sessionID is the registered session's id, "" before.
func (b *mcpBridge) sessionID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session
}

// keepSession registers the session and keeps it live until ctx ends.
// The place is read while initialize is awaited, and again for each later
// registration and each timed touch, so the session follows a checkout;
// the touch after a tool call sends the place last read, running no git.
func (b *mcpBridge) keepSession(ctx context.Context) {
	place := b.place(ctx)
	read := true
	select {
	case <-b.harnessSeen:
	case <-time.After(sessionRegisterWait):
	case <-ctx.Done():
		return
	}
	failed := false
	register := func() {
		if ctx.Err() != nil {
			return // input ended: no new session now
		}
		if !read {
			place = b.place(ctx)
		}
		read = false
		if err := b.register(ctx, place); err != nil {
			if !failed && ctx.Err() == nil {
				fmt.Fprintf(b.log, "vaquero mcp: the session isn't registered (trying again): %v\n", err)
			}
			failed = true
			return
		}
		failed = false
	}
	register()
	tick := time.NewTicker(sessionTouchEvery)
	defer tick.Stop()
	for {
		ticked := false
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			ticked = true
		case <-b.poke:
		}
		switch {
		case b.sessionID() != "":
			// A session the server no longer has is registered again at
			// once, so calls go without one for as short a time as can be.
			if ticked {
				place = b.place(ctx)
			}
			if b.touch(ctx, place) {
				register()
			}
		case ticked:
			register()
		}
	}
}

// newBridgeRepos makes the bridge's one gitread.Repos (its git version read
// once); a test records its commands.
var newBridgeRepos = gitread.New

// sessionPlace is what registration reports of where the bridge runs.
type sessionPlace struct {
	pid                    int
	worktree, root, branch string
}

// bridgePlace is the bridge's parent process (the harness; 0 when the
// bridge was orphaned to pid 1) and where its working directory sits in
// git (nothing outside a work tree, or without git), read through repos.
func bridgePlace(ctx context.Context, repos *gitread.Repos) sessionPlace {
	p := sessionPlace{pid: os.Getppid()}
	if p.pid <= 1 {
		p.pid = 0
	}
	if repos == nil {
		return p
	}
	if wd, err := os.Getwd(); err == nil {
		if g, err := repos.PlaceOf(ctx, wd); err == nil {
			p.worktree, p.root, p.branch = g.TopLevel, g.RepoRoot, g.Branch
		}
	}
	return p
}

// place is bridgePlace through the bridge's own repos.
func (b *mcpBridge) place(ctx context.Context) sessionPlace { return bridgePlace(ctx, b.repos) }

// register starts the session. It runs to its end (within
// sessionCallWait) even when ctx ends meanwhile, at exit, so the id of a
// session the server made is kept for endSession to end.
func (b *mcpBridge) register(ctx context.Context, p sessionPlace) error {
	ctx = context.WithoutCancel(ctx)
	b.mu.Lock()
	harness := b.harness
	b.mu.Unlock()
	var out api.SessionStarted
	if err := b.sessionCall(ctx, http.MethodPost, "/api/v1/sessions", map[string]any{
		"harness": harness, "model": b.model, "harness_pid": p.pid,
		"worktree": p.worktree, "repo_root": p.root, "branch": p.branch,
	}, &out); err != nil {
		return err
	}
	b.mu.Lock()
	b.session = out.Session.ID
	b.mu.Unlock()
	fmt.Fprintf(b.log, "vaquero mcp: session %s\n", out.Session.Name)
	for _, o := range out.Shared {
		fmt.Fprintf(b.log, "vaquero mcp: another live session shares this work: %s\n", sharedWords(o))
	}
	return nil
}

// sharedWords says where a sharing session is.
func sharedWords(o api.SharedSession) string {
	where := o.Session + " in " + o.Worktree
	switch {
	case o.Branch != "" && o.Worktree != "":
		where = o.Session + " on branch " + o.Branch + " in " + o.Worktree
	case o.Branch != "":
		where = o.Session + " on branch " + o.Branch
	}
	if o.Holds != "" {
		where += " (" + o.Holds + ")"
	}
	return where
}

// touch keeps the session live, and reports whether the server no longer
// has it (it lapsed while the machine slept, say, or was ended), which
// forgets its id. It sends p's branch (when the bridge's folder is in a
// work tree), and active when a tool call was forwarded since the last
// touch (VAQ-233): a timed touch alone is never activity.
func (b *mcpBridge) touch(ctx context.Context, p sessionPlace) (gone bool) {
	id := b.sessionID()
	body := map[string]any{}
	if p.worktree != "" {
		body["branch"] = p.branch
	}
	if b.called.Swap(false) {
		body["active"] = true
	}
	err := b.sessionCall(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/touch", body, nil)
	if e, ok := errors.AsType[*sessionStatus](err); ok && e.code == http.StatusNotFound {
		b.mu.Lock()
		if b.session == id {
			b.session = ""
		}
		b.mu.Unlock()
		return true
	}
	return false
}

// endSession ends the session, within sessionCallWait.
func (b *mcpBridge) endSession(ctx context.Context) {
	id := b.sessionID()
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sessionCallWait)
	defer cancel()
	if err := b.sessionCall(ctx, http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(id), nil, nil); err != nil {
		fmt.Fprintf(b.log, "vaquero mcp: the session didn't end: %v\n", err)
	}
}

// sessionStatus is a session call the server refused.
type sessionStatus struct{ code int }

func (e *sessionStatus) Error() string {
	return fmt.Sprintf("the server answered %d %s", e.code, http.StatusText(e.code))
}

// sessionCall sends one session request, within sessionCallWait.
func (b *mcpBridge) sessionCall(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, sessionCallWait)
	defer cancel()
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	b.headers(req)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &sessionStatus{res.StatusCode}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}
