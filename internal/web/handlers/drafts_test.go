package handlers_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

var draftField = regexp.MustCompile(`name="draft" value="([0-9A-Z]{26})"`)

// formDraft is the draft id a page's form carries.
func formDraft(t *testing.T, body string) string {
	t.Helper()
	m := draftField.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no draft field in:\n%s", body)
	}
	return m[1]
}

func TestDraftUpload(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	draft := idgen.New()
	path := "/p/VAQ/drafts/" + draft + "/attachments"
	events := func() int64 { n, _ := e.Deps.R.MaxEventSeq(bg); return n }
	before := events()

	real := realPNG(t, 40, 30)
	u := uploadOK(t, c.Upload(path, "shot.png", "image/png", real))
	if !u.Image || u.Name != "shot.png" || u.URL != "/attachments/"+u.ID+"/shot.png" || u.Markdown != "![shot.png]("+u.URL+")" {
		t.Fatalf("%+v", u)
	}
	pa, err := e.Deps.R.GetPendingAttachment(bg, u.ID)
	if err != nil || pa.DraftID != draft || pa.ProjectID != p.ID || pa.Size != int64(len(real)) {
		t.Fatalf("%+v %v", pa, err)
	}
	if n, _ := e.Deps.R.CountAttachments(bg); n != 1 {
		t.Fatalf("count %d", n)
	}
	// The admin page's Storage count agrees with the boot lock's.
	if tot, err := e.Deps.R.AttachmentTotals(bg); err != nil || tot.Count != 1 || tot.Size != int64(len(real)) {
		t.Fatalf("admin totals %+v %v", tot, err)
	}
	if events() != before {
		t.Fatal("an upload to a draft wrote an event")
	}
	if len(blobKeys(t, e)) != 2 { // the bytes and the preview
		t.Fatalf("keys %v", blobKeys(t, e))
	}

	t.Run("bad draft id", func(t *testing.T) {
		r := c.Upload("/p/VAQ/drafts/not-a-ulid/attachments", "a.png", "image/png", pngBytes)
		if r.Status != http.StatusUnprocessableEntity || failMessage(t, r) != "Reload the form and add the file again." {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	})
	t.Run("unknown project", func(t *testing.T) {
		if r := c.Upload("/p/NOPE/drafts/"+draft+"/attachments", "a.png", "image/png", pngBytes); r.Status != http.StatusNotFound {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	})
	t.Run("too large", func(t *testing.T) {
		r := c.Upload(path, "big.bin", "", make([]byte, core.MaxAttachment+1))
		if r.Status != http.StatusRequestEntityTooLarge || failMessage(t, r) != "Files can be at most 10 MB." {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	})
	t.Run("cross site", func(t *testing.T) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fw, _ := mw.CreateFormFile("file", "x.png")
		fw.Write(pngBytes)
		mw.Close()
		req := httptest.NewRequest(http.MethodPost, path, &b)
		req.Host = "127.0.0.1"
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		e.Server.Config.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%d", rec.Code)
		}
	})
	if n, _ := e.Deps.R.CountAttachments(bg); n != 1 {
		t.Fatalf("refusals left rows: %d", n)
	}
	t.Run("archived project", func(t *testing.T) {
		if err := e.Deps.Core.SetProjectArchived(bg, e.Deps.Actor.ID, p.ID, true); err != nil {
			t.Fatal(err)
		}
		r := c.Upload(path, "a.png", "image/png", pngBytes)
		if r.Status != http.StatusUnprocessableEntity {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		if n, _ := e.Deps.R.CountAttachments(bg); n != 1 {
			t.Fatalf("archived project took a file: %d", n)
		}
		if got := len(blobKeys(t, e)); got != 2 {
			t.Fatalf("refused upload left bytes: %v", blobKeys(t, e))
		}
	})
}

func TestPendingServedToUploaderOnly(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()
	draft := idgen.New()
	real := realPNG(t, 40, 30)
	u := uploadOK(t, c.Upload("/p/VAQ/drafts/"+draft+"/attachments", "shot.png", "image/png", real))

	// The uploader (the web's actor, the owner) gets the bytes and the preview.
	r := c.Get(u.URL)
	if r.Status != 200 || r.Body != string(real) || r.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("original: %d", r.Status)
	}
	assertAttachmentHeaders(t, r)
	if r := c.Get("/thumbs/" + u.ID); r.Status != 200 {
		t.Fatalf("preview: %d", r.Status)
	}

	if r := c.Get("/attachments/" + u.ID + "/other.png"); r.Status != http.StatusFound {
		t.Fatalf("name redirect: %d", r.Status)
	}

	// Another actor's pending file is the same 404 as an unknown id.
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	id := idgen.New()
	key := "attachments/" + webtest.Instance + "/" + strings.ToLower(id)
	if err := e.Deps.Blobs.Put(bg, key, bytes.NewReader(pngBytes), int64(len(pngBytes)), "image/png"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddPendingAttachment(bg, agent.ID, p.ID, idgen.New(), core.AttachmentInput{ID: id, Name: "theirs.png", ContentType: "image/png", BlobKey: key, Size: int64(len(pngBytes))}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/attachments/" + id + "/theirs.png", "/attachments/" + id, "/thumbs/" + id} {
		if r := c.Get(path); r.Status != http.StatusNotFound {
			t.Errorf("%s: %d", path, r.Status)
		}
	}
	nonce := regexp.MustCompile(`nonce="[^"]*"`)
	unknown := c.Get("/attachments/" + idgen.New() + "/x.png")
	if r := c.Get("/attachments/" + id + "/theirs.png"); nonce.ReplaceAllString(r.Body, "") != nonce.ReplaceAllString(unknown.Body, "") {
		t.Error("another actor's file reads differently from an unknown id")
	}

	// The API never serves a pending file, to the owner's token or an
	// agent's.
	tok := e.Token(t)
	for _, agentName := range []string{"", "claude"} {
		ac := e.Client()
		ac.Agent = agentName
		if r := ac.API("GET", "/api/v1/attachments/"+id, tok, nil); r.Status != http.StatusNotFound {
			t.Errorf("api as %q: %d", agentName, r.Status)
		}
		if r := ac.API("GET", "/api/v1/attachments/"+u.ID, tok, nil); r.Status != http.StatusNotFound {
			t.Errorf("api as %q, uploader's: %d", agentName, r.Status)
		}
	}

	// Claimed, the ticket's normal rules apply: the same URL serves.
	tk, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "With", DraftID: draft})
	if err != nil {
		t.Fatal(err)
	}
	_ = tk
	if r := c.Get(u.URL); r.Status != 200 || r.Body != string(real) {
		t.Fatalf("claimed: %d", r.Status)
	}
	if _, err := e.Deps.R.GetPendingAttachment(bg, u.ID); err == nil {
		t.Fatal("still pending")
	}
}

func TestNewTicketDraftKept(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	page := c.Get("/p/VAQ/new")
	draft := formDraft(t, page.Body)
	contains(t, page.Body, `data-attach-url="/p/VAQ/drafts/`+draft+`/attachments"`)
	if other := formDraft(t, c.Get("/p/VAQ/new").Body); other == draft {
		t.Fatal("two forms share a draft id")
	}
	u := uploadOK(t, c.Upload("/p/VAQ/drafts/"+draft+"/attachments", "shot.png", "image/png", pngBytes))

	// A refused create (no title) keeps the draft id and the typed body.
	r := c.Post("/p/VAQ/tickets", url.Values{"title": {" "}, "body": {u.Markdown}, "draft": {draft}})
	if r.Status != 422 {
		t.Fatalf("%d", r.Status)
	}
	if got := formDraft(t, r.Body); got != draft {
		t.Fatalf("draft changed: %s", got)
	}
	contains(t, r.Body, "Enter a title.", "shot.png")
	if _, err := e.Deps.R.GetPendingAttachment(bg, u.ID); err != nil {
		t.Fatalf("the refusal lost the file: %v", err)
	}

	// A posted value that isn't a draft id is replaced by a new one.
	r = c.Post("/p/VAQ/tickets", url.Values{"title": {" "}, "draft": {"junk"}})
	if got := formDraft(t, r.Body); !idgen.Valid(got) {
		t.Fatalf("draft %q", got)
	}

	// The next create claims the file.
	r = c.Post("/p/VAQ/tickets", url.Values{"title": {"Pasted"}, "body": {u.Markdown}, "draft": {draft}})
	if r.Status != 303 || r.Location != "/t/VAQ-1" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	a, err := e.Deps.R.GetAttachment(bg, u.ID)
	if err != nil || a.Name != "shot.png" {
		t.Fatalf("%+v %v", a, err)
	}
	contains(t, c.Follow(r).Body, "shot.png")
}

func TestQuickCreateDraft(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	r := c.Get("/p/VAQ/new/fields")
	draft := formDraft(t, r.Body)
	contains(t, r.Body, `data-attach-url="/p/VAQ/drafts/`+draft+`/attachments"`)
	u := uploadOK(t, c.Upload("/p/VAQ/drafts/"+draft+"/attachments", "shot.png", "image/png", pngBytes))
	res := c.PostHX("/tickets/new", url.Values{"project": {"VAQ"}, "title": {"Quick"}, "more": {"1"}, "body": {u.Markdown}, "draft": {draft}})
	if res.Status != http.StatusNoContent {
		t.Fatalf("%d %s", res.Status, res.Body)
	}
	if _, err := e.Deps.R.GetAttachment(bg, u.ID); err != nil {
		t.Fatalf("not claimed: %v", err)
	}
	// A refused quick create keeps the draft.
	res = c.PostHX("/tickets/new", url.Values{"project": {"VAQ"}, "title": {" "}, "more": {"1"}, "draft": {draft}})
	if res.Status != 422 || formDraft(t, res.Body) != draft {
		t.Fatalf("%d", res.Status)
	}
}

// Switching project in quick create after pasting: the fields are asked
// for again with the draft, and creating in the other project moves the
// draft's files there and claims them (the body's links keep working).
func TestQuickCreateSwitchProjectCarriesDraft(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	if _, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	draft := formDraft(t, c.Get("/p/VAQ/new/fields").Body)
	u := uploadOK(t, c.Upload("/p/VAQ/drafts/"+draft+"/attachments", "shot.png", "image/png", pngBytes))

	r := c.Get("/p/OTH/new/fields?draft=" + draft + "&body=" + url.QueryEscape(u.Markdown))
	if got := formDraft(t, r.Body); got != draft {
		t.Fatalf("the fields minted a new draft: %s", got)
	}
	contains(t, r.Body, `data-attach-url="/p/OTH/drafts/`+draft+`/attachments"`, "shot.png")

	res := c.PostHX("/tickets/new", url.Values{"project": {"OTH"}, "title": {"Switched"}, "more": {"1"}, "body": {u.Markdown}, "draft": {draft}})
	if res.Status != http.StatusNoContent {
		t.Fatalf("%d %s", res.Status, res.Body)
	}
	tk, err := e.Deps.R.GetAttachment(bg, u.ID)
	if err != nil {
		t.Fatalf("not claimed in the other project: %v", err)
	}
	if _, err := e.Deps.R.GetPendingAttachment(bg, u.ID); err == nil {
		t.Fatal("still pending")
	}
	got, err := e.Deps.R.GetTicket(bg, tk.TicketID)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.Deps.R.GetProjectByKey(bg, "OTH")
	if err != nil || got.ProjectID != p.ID {
		t.Fatalf("ticket in %s, want OTH: %v", got.ProjectID, err)
	}
}
