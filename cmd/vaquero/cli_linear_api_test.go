package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// fakeLinearKey is distinctive, so a test can look for it anywhere.
const fakeLinearKey = "lin_api_FAKEtestKEY_7Qz9xW3vR8"

// fakeLinear is a stand-in for Linear's GraphQL endpoint, serving canned
// answers in the shape Linear documents, and recording every request.
type fakeLinear struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex
	got []fakeRequest
	// answer, when set, answers in place of the canned data.
	answer func(w http.ResponseWriter, q fakeRequest) bool
}

type fakeRequest struct {
	Auth, ContentType string
	Query             string         `json:"query"`
	Variables         map[string]any `json:"variables"`
}

func (f *fakeLinear) requests() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

// page is a connection with its pageInfo.
func page(next string, nodes ...any) map[string]any {
	pi := map[string]any{"hasNextPage": next != "", "endCursor": nil}
	if next != "" {
		pi["endCursor"] = next
	}
	if nodes == nil {
		nodes = []any{}
	}
	return map[string]any{"pageInfo": pi, "nodes": nodes}
}

func name(s string) map[string]any { return map[string]any{"name": s} }

func ident(s string) map[string]any { return map[string]any{"identifier": s} }

func rel(kind, to string) map[string]any {
	return map[string]any{"type": kind, "relatedIssue": ident(to)}
}

// issue is an issue node; extra overrides its fields.
func issue(id, identifier, title, state, stateType string, extra map[string]any) map[string]any {
	m := map[string]any{
		"id": id, "identifier": identifier, "title": title, "description": nil, "priority": 0,
		"url":        "https://linear.app/acme/issue/" + strings.ToLower(identifier) + "/x",
		"archivedAt": nil, "state": map[string]any{"name": state, "type": stateType},
		"parent": nil, "assignee": nil,
		"labels": page(""), "comments": page(""), "relations": page(""), "attachments": page(""),
	}
	maps.Copy(m, extra)
	return m
}

// startFakeLinear serves the team ENG in two issue pages, with ENG-1's
// comments in two pages too.
func startFakeLinear(t *testing.T) *fakeLinear {
	t.Helper()
	f := &fakeLinear{t: t}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q fakeRequest
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Errorf("fake Linear: %v", err)
		}
		q.Auth, q.ContentType = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		f.mu.Lock()
		f.got = append(f.got, q)
		answer := f.answer
		f.mu.Unlock()
		if r.Method != "POST" {
			t.Errorf("fake Linear: %s", r.Method)
		}
		if answer != nil && answer(w, q) {
			return
		}
		data := f.data(q)
		if data == nil {
			t.Errorf("fake Linear: unexpected query %s %v", q.Query, q.Variables)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(f.srv.Close)
	linearEndpoint, linearTransport = f.srv.URL+"/graphql", f.srv.Client().Transport
	t.Cleanup(func() { linearEndpoint, linearTransport = "https://linear.invalid/graphql", nil })
	return f
}

func (f *fakeLinear) data(q fakeRequest) any {
	after, _ := q.Variables["after"].(string)
	switch {
	case strings.Contains(q.Query, "teams(filter: {key: {eq: $key}})"):
		if q.Variables["key"] != "ENG" {
			return map[string]any{"teams": page("")}
		}
		return map[string]any{"teams": page("", map[string]any{"id": "team-1", "key": "ENG", "name": "Engineering"})}
	case strings.Contains(q.Query, "team(id: $team) { issues(first: 25, after: $after, includeArchived: true)"):
		if q.Variables["team"] != "team-1" {
			return nil
		}
		switch after {
		case "":
			return map[string]any{"team": map[string]any{"issues": page("issues-2",
				issue("i1", "ENG-1", "Set up the build", "Done", "completed", map[string]any{
					"description": "Build it.\n", "priority": 2, "assignee": name("Ada Lovelace"),
					"labels": page("", name("Backend")),
					"comments": page("c-2", map[string]any{"body": "First, from Ada.", "createdAt": "2026-01-02T10:00:00.000Z",
						"user": name("Ada Lovelace"), "botActor": nil, "externalUser": nil}),
					"relations": page("", rel("blocks", "ENG-2"), rel("related", "ENG-3"), rel("similar", "ENG-2")),
					"attachments": page("", map[string]any{"title": "Design doc", "url": "https://example.com/doc"},
						map[string]any{"title": "Old file", "url": "ftp://example.com/old"}),
				}),
				issue("i2", "ENG-2", "Sort the settings page", "Todo", "unstarted", map[string]any{"parent": ident("ENG-1"), "priority": 4}),
				issue("i4", "ENG-4", "Old idea", "Backlog", "backlog", map[string]any{"archivedAt": "2026-01-05T00:00:00.000Z"}),
			)}}
		case "issues-2":
			return map[string]any{"team": map[string]any{"issues": page("",
				issue("i3", "ENG-3", "Retry the nightly sync", "Triage", "triage", map[string]any{
					"parent":    ident("DES-9"),
					"relations": page("", rel("related", "ENG-1"), rel("blocks", "DES-2"), rel("duplicate", "ENG-5")),
				}),
				issue("i5", "ENG-5", "Same as ENG-3", "Duplicate", "duplicate", nil),
				issue("i7", "ENG-7", "Try the new parser", "QA", "started", nil),
			)}}
		}
	case strings.Contains(q.Query, "issue(id: $id) { comments(first: 100, after: $after)"):
		if q.Variables["id"] == "i1" && after == "c-2" {
			return map[string]any{"issue": map[string]any{"comments": page("", map[string]any{"body": "Second, from a bot.",
				"createdAt": "2026-01-03T11:30:00.000Z", "user": nil, "botActor": name("GitHub"), "externalUser": nil})}}
		}
	}
	return nil
}

// linearEnv is a CLI env with a fake Linear, the key in LINEAR_API_KEY,
// and the server's log and every request it gets recorded.
type linearEnv struct {
	env     *webtest.Env
	linear  *fakeLinear
	log     *bytes.Buffer
	logW    *lockedWriter // mcp.go's: the log is read under its lock
	mu      sync.Mutex
	writes  []string // METHOD path of each request that isn't a GET
	traffic bytes.Buffer
	backups string
}

func newLinearEnv(t *testing.T) *linearEnv {
	t.Helper()
	e := cliEnv(t)
	le := &linearEnv{env: e, linear: startFakeLinear(t), log: &bytes.Buffer{}, backups: e.Deps.BackupDir}
	le.logW = &lockedWriter{w: le.log}
	e.Deps.Logger = slog.New(slog.NewTextHandler(le.logW, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.Rebuild()
	e.Wrap(func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			le.mu.Lock()
			if r.Method != "GET" {
				le.writes = append(le.writes, r.Method+" "+r.URL.Path)
			}
			for k, v := range r.Header {
				le.traffic.WriteString(k + ": " + strings.Join(v, ",") + "\n")
			}
			le.traffic.Write(body)
			le.mu.Unlock()
			h.ServeHTTP(w, r)
		})
	})
	t.Setenv("LINEAR_API_KEY", fakeLinearKey)
	return le
}

// noKey fails the test when the key shows anywhere Vaquero wrote or
// received.
func (le *linearEnv) noKey(t *testing.T, texts ...string) {
	t.Helper()
	le.logW.mu.Lock()
	log := le.log.String()
	le.logW.mu.Unlock()
	le.mu.Lock()
	defer le.mu.Unlock()
	for i, s := range append(texts, log, le.traffic.String()) {
		if strings.Contains(s, fakeLinearKey) {
			t.Fatalf("the key shows in text %d", i)
		}
	}
}

func snapshots(t *testing.T, dir string) []appdb.BackupInfo {
	t.Helper()
	all, err := appdb.ListBackups(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return all
}

// VAQ-343: a dry run reads every page from Linear, with the key as
// Linear documents it, and writes nothing to Vaquero: no project, no
// snapshot, no request but GETs.
func TestImportLinearAPIDryRun(t *testing.T) {
	le := newLinearEnv(t)
	code, out, errOut := cli(t, "import", "linear", "--team", "eng", "--dry-run")
	if code != 0 {
		t.Fatalf("%d %q", code, errOut)
	}
	for _, want := range []string{
		"Dry run: nothing was written to Vaquero.",
		"Would import 5 tickets from team ENG into ENG (Engineering), a new project.",
		"  Triage: 1\n", "  Todo: 1\n", "  QA: 1\n", "  Done: 1\n", "  Duplicate: 1\n",
		"New statuses it would add to ENG: Triage (backlog), Duplicate (cancelled), QA (in progress).",
		"Would add 2 comments, 3 links, 1 sub-ticket and 6 references.",
		"  1 issue, archived in Linear\n",
		"  ENG-1: an attachment whose address isn't an http or https URL\n",
		"  ENG-1 is similar to ENG-2: Vaquero has no such link\n",
		"  ENG-3's parent DES-9, which isn't in this import\n",
		"  ENG-3 blocks DES-2, which isn't in this import\n",
		"Not read from Linear: estimates, cycles,",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if got := projectKeys(t); !slices.Equal(got, []string{"VAQ"}) {
		t.Fatal(got)
	}
	if s := snapshots(t, le.backups); len(s) != 0 {
		t.Fatalf("a dry run took a snapshot: %+v", s)
	}
	if len(le.writes) != 0 {
		t.Fatalf("a dry run wrote: %v", le.writes)
	}

	// Every request carried the key as Linear documents it (no Bearer),
	// and the pages were followed: two issue pages, two comment pages.
	reqs := le.linear.requests()
	var afters []string
	for _, q := range reqs {
		if q.Auth != fakeLinearKey || q.ContentType != "application/json" {
			t.Fatalf("auth %q, content type %q", strings.ReplaceAll(q.Auth, fakeLinearKey, "KEY"), q.ContentType)
		}
		if a, ok := q.Variables["after"].(string); ok {
			afters = append(afters, a)
		}
	}
	if len(reqs) != 4 || !slices.Equal(afters, []string{"issues-2", "c-2"}) {
		t.Fatalf("%d requests, afters %v", len(reqs), afters)
	}
	le.noKey(t, out, errOut)

	// --json says the same.
	var res linearAPIResult
	if err := json.Unmarshal([]byte(mustCLI(t, "import", "linear", "--team", "ENG", "--dry-run", "--json")), &res); err != nil {
		t.Fatal(err)
	}
	if !res.DryRun || res.Team != "ENG" || len(res.Projects) != 1 || res.Projects[0].Tickets != 5 || !res.Projects[0].Created ||
		res.Comments != 2 || res.Links != 3 || res.SubTickets != 1 || res.References != 6 || res.Archived != 1 ||
		len(res.NotCarried) != 4 || len(res.ByStatus) != 5 || res.Snapshot != "" {
		t.Fatalf("%+v", res)
	}
}

// VAQ-343: a real import saves a snapshot before its first write, then
// makes the tickets with their numbers, comments with their authors,
// parents, links and references; what it can't carry is listed.
func TestImportLinearAPIImports(t *testing.T) {
	le := newLinearEnv(t)
	code, out, errOut := cli(t, "import", "linear", "--team", "ENG")
	if code != 0 {
		t.Fatalf("%d %q", code, errOut)
	}
	for _, want := range []string{
		"Saved a snapshot first: vaquero-preimport-",
		"Imported 5 tickets from team ENG into ENG (Engineering), a new project.",
		"New statuses in ENG: Triage (backlog), Duplicate (cancelled), QA (in progress).",
		"Added 2 comments, 3 links, 1 sub-ticket and 6 references.",
		"  ENG-3's parent DES-9, which isn't in this import\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if len(le.writes) == 0 || le.writes[0] != "POST /api/v1/backups/snapshot" {
		t.Fatalf("the first write wasn't the snapshot: %v", le.writes)
	}
	if s := snapshots(t, le.backups); len(s) != 1 || s[0].Kind != appdb.KindPreImport {
		t.Fatalf("%+v", s)
	}

	one := showJSON(t, "ENG-1")
	if one.Title != "Set up the build" || one.Status != "Done" || one.Priority != 2 || !slices.Equal(one.Tags, []string{"Backend"}) ||
		one.Body != "Build it.\n\nAssigned in Linear to Ada Lovelace." {
		t.Fatalf("%+v", one)
	}
	if len(one.Comments) != 2 ||
		one.Comments[0].Body != "Ada Lovelace wrote in Linear on 2026-01-02 10:00 UTC:\n\nFirst, from Ada." ||
		one.Comments[1].Body != "GitHub wrote in Linear on 2026-01-03 11:30 UTC:\n\nSecond, from a bot." {
		t.Fatalf("%+v", one.Comments)
	}
	var refs []string
	for _, r := range one.References {
		refs = append(refs, r.Kind+" "+r.Target+" "+r.Label)
	}
	if !slices.Equal(refs, []string{"other https://linear.app/acme/issue/eng-1/x ENG-1 in Linear", "other https://example.com/doc Design doc"}) {
		t.Fatalf("%q", refs)
	}
	var links []string
	for _, l := range one.Links {
		links = append(links, l.Direction+" "+l.Kind+" "+l.Key)
	}
	slices.Sort(links)
	if !slices.Equal(links, []string{"out blocks ENG-2", "out relates ENG-3"}) {
		t.Fatalf("%q", links)
	}
	if len(one.SubTickets) != 1 || one.SubTickets[0].Key != "ENG-2" {
		t.Fatalf("%+v", one.SubTickets)
	}
	if two := showJSON(t, "ENG-2"); two.Parent != "ENG-1" || two.Priority != 4 || two.Status != "Todo" || strings.Contains(two.Body, "Assigned") {
		t.Fatalf("%+v", two)
	}
	three := showJSON(t, "ENG-3")
	if three.Parent != "" || three.Status != "Triage" || len(three.Links) != 2 {
		t.Fatalf("%+v", three)
	}
	if five := showJSON(t, "ENG-5"); five.Status != "Duplicate" || len(five.Links) != 1 || five.Links[0].Kind != "duplicates" || five.Links[0].Direction != "in" {
		t.Fatalf("%+v", five)
	}
	if code, _, _ := cli(t, "ticket", "show", "ENG-4"); code != 1 {
		t.Fatal("the archived issue was made")
	}
	var ss []api.Status
	if err := json.Unmarshal([]byte(mustCLI(t, "statuses", "ENG", "--json")), &ss); err != nil {
		t.Fatal(err)
	}
	cat := map[string]string{}
	for _, s := range ss {
		cat[s.Name] = s.Category
	}
	if cat["Triage"] != "backlog" || cat["Duplicate"] != "cancelled" || cat["QA"] != "in_progress" || len(ss) != 9 {
		t.Fatalf("%v", cat)
	}
	le.logW.mu.Lock()
	logged := le.log.Len()
	le.logW.mu.Unlock()
	if logged == 0 {
		t.Fatal("the server logged nothing, so the log check means nothing")
	}
	le.noKey(t, out, errOut)

	// The project now has tickets: refused, nothing more written, no
	// second snapshot.
	code, _, errOut = cli(t, "import", "linear", "--team", "ENG")
	if code != 1 || !strings.Contains(errOut, "ENG already has tickets") || !strings.Contains(errOut, "Nothing was imported.") {
		t.Fatalf("%d %q", code, errOut)
	}
	if s := snapshots(t, le.backups); len(s) != 1 {
		t.Fatalf("%+v", s)
	}
}

// --project fills an empty project under another key, keeping numbers.
func TestImportLinearAPIIntoAnotherKey(t *testing.T) {
	newLinearEnv(t)
	mustCLI(t, "project", "new", "OPS", "Operations")
	out := mustCLI(t, "import", "linear", "--team", "ENG", "--project", "ops")
	if !strings.Contains(out, "Imported 5 tickets from team ENG into OPS (Operations).") {
		t.Fatalf("%s", out)
	}
	if tk := showJSON(t, "OPS-2"); tk.Parent != "OPS-1" {
		t.Fatalf("%+v", tk)
	}
	if tk := showJSON(t, "OPS-7"); tk.Title != "Try the new parser" {
		t.Fatalf("%+v", tk)
	}
}

// The key: from a key file (never a symbolic link or anything but a
// regular file), never in a message; Linear's refusals and limits are one
// clear line; a redirect is never followed, so the key goes nowhere else.
func TestImportLinearAPIKeyAndRefusals(t *testing.T) {
	le := newLinearEnv(t)
	t.Setenv("LINEAR_API_KEY", "")
	if code, _, errOut := cli(t, "import", "linear", "--team", "ENG"); code != 2 || !strings.Contains(errOut, "set LINEAR_API_KEY, or give --key-file PATH") {
		t.Fatalf("%d %q", code, errOut)
	}
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "linear.key")
	if err := os.WriteFile(keyFile, []byte("  "+fakeLinearKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.key")
	if err := os.Symlink(keyFile, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ file, want string }{
		{link, "is a symbolic link"},
		{dir, "isn't a regular file"},
		{filepath.Join(dir, "none"), "can't read the key file"},
	} {
		code, out, errOut := cli(t, "import", "linear", "--team", "ENG", "--key-file", c.file, "--dry-run")
		if code != 1 || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "Nothing was imported.") {
			t.Fatalf("%s: %d %q", c.file, code, errOut)
		}
		le.noKey(t, out, errOut)
	}
	if n := len(le.linear.requests()); n != 0 {
		t.Fatalf("%d requests to Linear without a key", n)
	}
	out := mustCLI(t, "import", "linear", "--team", "ENG", "--key-file", keyFile, "--dry-run")
	if !strings.Contains(out, "Would import 5 tickets") {
		t.Fatalf("%s", out)
	}
	t.Setenv("LINEAR_API_KEY", fakeLinearKey)

	refusal := func(status int, header map[string]string, body string) {
		le.linear.mu.Lock()
		le.linear.answer = func(w http.ResponseWriter, _ fakeRequest) bool {
			for k, v := range header {
				w.Header().Set(k, v)
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return true
		}
		le.linear.mu.Unlock()
	}
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect was followed, Authorization %t", r.Header.Get("Authorization") != "")
	}))
	defer other.Close()
	for _, c := range []struct {
		status int
		header map[string]string
		body   string
		want   string
	}{
		{401, nil, `{"errors":[{"message":"Authentication required, not authenticated"}]}`, "Linear refused the API key; check LINEAR_API_KEY or the key file"},
		{429, map[string]string{"Retry-After": "30"}, `{"errors":[{"message":"Rate limit exceeded","extensions":{"code":"RATELIMITED"}}]}`, "Linear's rate limit for this key was reached; try again in 30 seconds."},
		{200, nil, `{"errors":[{"message":"Too many","extensions":{"code":"RATELIMITED"}}]}`, "Linear's rate limit for this key was reached; try again."},
		{400, nil, `{"errors":[{"message":"Bad key ` + fakeLinearKey + ` \u001b[31m here"}]}`, "Linear refused the request: Bad key [key] [31m here."},
		{500, nil, `oops`, "Linear answered HTTP 500."},
		{307, map[string]string{"Location": other.URL + "/graphql"}, ``, "Linear answered with a redirect (HTTP 307), which the import doesn't follow."},
	} {
		refusal(c.status, c.header, c.body)
		code, out, errOut := cli(t, "import", "linear", "--team", "ENG")
		if code != 1 || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "Nothing was imported.") {
			t.Fatalf("%d: %d %q", c.status, code, errOut)
		}
		le.noKey(t, out, errOut)
	}
	le.linear.mu.Lock()
	le.linear.answer = nil
	le.linear.mu.Unlock()

	// An https endpoint only.
	linearEndpoint = strings.Replace(le.linear.srv.URL, "https://", "http://", 1)
	if code, _, errOut := cli(t, "import", "linear", "--team", "ENG"); code != 1 || !strings.Contains(errOut, "isn't an https address") {
		t.Fatalf("%d %q", code, errOut)
	}
	linearEndpoint = le.linear.srv.URL + "/graphql"

	// A team the key can't read.
	if code, _, errOut := cli(t, "import", "linear", "--team", "XYZ"); code != 1 || !strings.Contains(errOut, "Linear has no team XYZ that this key can read") {
		t.Fatalf("%d %q", code, errOut)
	}
	if got := projectKeys(t); !slices.Equal(got, []string{"VAQ"}) || len(le.writes) != 0 {
		t.Fatal(got, le.writes)
	}
}

// An issue core would refuse stops the import before anything is
// written, as a bad CSV row does.
func TestImportLinearAPIRefusesBadIssues(t *testing.T) {
	le := newLinearEnv(t)
	le.linear.answer = func(w http.ResponseWriter, q fakeRequest) bool {
		if !strings.Contains(q.Query, "issues(") {
			return false
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"team": map[string]any{"issues": page("",
			issue("i1", "ENG-1", "a\u202eb", "Todo", "unstarted", nil),
			issue("i2", "ENG-2", "Fine", "Todo", "unstarted", map[string]any{"priority": 9}),
			issue("i3", "ENG-3", "Fine", "Todo", "unstarted", map[string]any{
				"comments": page("", map[string]any{"body": "x\x00y", "createdAt": "2026-01-02T10:00:00Z", "user": name("Ada")})}),
		)}}})
		return true
	}
	code, _, errOut := cli(t, "import", "linear", "--team", "ENG")
	for _, want := range []string{"team ENG can't be imported", "ENG-1's title has hidden control characters",
		"ENG-2's priority 9 isn't one Linear documents", "a comment on ENG-3 has hidden control characters", "Nothing was imported."} {
		if code != 1 || !strings.Contains(errOut, want) {
			t.Fatalf("%d %q: want %q", code, errOut, want)
		}
	}
	if len(le.writes) != 0 || len(snapshots(t, le.backups)) != 0 {
		t.Fatal(le.writes)
	}
}

// A file and --team together, or the API form's flags with a file, are
// usage errors; so is neither.
func TestImportLinearAPIUsage(t *testing.T) {
	cliEnv(t)
	for _, args := range [][]string{
		{"import", "linear", linearSample, "--team", "ENG"},
		{"import", "linear", linearSample, "--dry-run"},
		{"import", "linear", linearSample, "--key-file", "k"},
		{"import", "linear"},
		{"import", "linear", "--team", "E NG"},
	} {
		if code, _, errOut := cli(t, args...); code != 2 || !strings.Contains(errOut, "vaquero import linear --team KEY") {
			t.Fatalf("%v: %d %q", args, code, errOut)
		}
	}
	if code, _, errOut := cli(t, "import", "linear", "--team", "ENG", "--agent", "bot"); code != 2 || !strings.Contains(errOut, "runs as the owner") {
		t.Fatalf("%d %q", code, errOut)
	}
}

// A misbehaving Linear stops the read, never silently short: a cursor
// given twice, or a null team part way.
func TestImportLinearAPIRefusesBadPages(t *testing.T) {
	le := newLinearEnv(t)
	for _, c := range []struct {
		name, want string
		team       any
	}{
		{"repeated cursor", "Linear gave the same page cursor twice", map[string]any{"issues": page("again", issue("i1", "ENG-1", "One", "Todo", "unstarted", nil))}},
		{"null team", "Linear's answer isn't one the import can read", nil},
	} {
		le.linear.answer = func(w http.ResponseWriter, q fakeRequest) bool {
			if !strings.Contains(q.Query, "team(id: $team)") {
				return false
			}
			after, _ := q.Variables["after"].(string)
			if c.team == nil && after == "" {
				return false // the first page is real, the second null
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"team": c.team}})
			return true
		}
		code, out, errOut := cli(t, "import", "linear", "--team", "ENG", "--dry-run")
		if code != 1 || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "Nothing was imported.") {
			t.Fatalf("%s: %d %q %q", c.name, code, out, errOut)
		}
	}
}

// An import stopped part way names the snapshot taken before it.
func TestImportLinearAPIStoppedNamesSnapshot(t *testing.T) {
	le := newLinearEnv(t)
	e, ctx := le.env, context.Background()
	linearBeforeTicket = func(key string, number int64) {
		if number == 2 {
			p, err := e.Deps.R.GetProjectByKey(ctx, "ENG")
			if err == nil {
				err = e.Deps.Core.SetProjectArchived(ctx, e.Deps.Actor.ID, p.ID, true)
			}
			if err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { linearBeforeTicket = nil })
	code, _, errOut := cli(t, "import", "linear", "--team", "ENG")
	snaps := snapshots(t, le.backups)
	if len(snaps) != 1 {
		t.Fatalf("%d snapshots", len(snaps))
	}
	for _, want := range []string{"stopped at ENG-2", "So far it imported 1 ticket into ENG.", "The snapshot from before it is " + snaps[0].Name + "."} {
		if code != 1 || !strings.Contains(errOut, want) {
			t.Fatalf("%d %q: want %q", code, errOut, want)
		}
	}
	le.noKey(t, errOut)
}
