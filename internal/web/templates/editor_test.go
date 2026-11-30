package templates_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// editorBoxes are the textareas app.js mounts the editor on, by id.
var editorBox = regexp.MustCompile(`(?s)<textarea\b[^>]*\bdata-editor\b[^>]*>`)

func attr(tag, name string) string {
	m := regexp.MustCompile(`\b` + name + `="([^"]*)"`).FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	return m[1]
}

// boxesByID is the page's editor textareas, keyed by id.
func boxesByID(body string) map[string]string {
	out := map[string]string{}
	for _, tag := range editorBox.FindAllString(body, -1) {
		out[attr(tag, "id")] = tag
	}
	return out
}

// TestMarkdownEditorMarkup (AD-R5): the five body boxes are
// textarea[data-editor] with their heights; the description, plan and
// comment boxes upload to the ticket; each label has its id, which the box
// names; the inbox's note boxes stay plain textareas.
func TestMarkdownEditorMarkup(t *testing.T) {
	e := webtest.New(t)
	ctx := t.Context()
	p, err := e.Deps.Core.CreateProject(ctx, e.Deps.Actor.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := e.Deps.Core.CreateTicket(ctx, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "Boxes", Body: "Text."})
	if err != nil {
		t.Fatal(err)
	}
	cm, err := e.Deps.Core.AddComment(ctx, e.Deps.Actor.ID, tk.ID, "Hello.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AskDecision(ctx, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{tk.ID}, Kind: "question", Question: "Which?"}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	const attach = "/t/VAQ-1/attachments"
	for _, tc := range []struct {
		path, id, rows, attach string
	}{
		{"/t/VAQ-1?edit=description", "f-body", "12", attach},
		{"/t/VAQ-1?edit=plan", "plan-body", "16", ""},
		{"/t/VAQ-1", "comment-body", "4", attach},
		{"/t/VAQ-1?edit=" + cm.ID, "c-body-" + cm.ID, "4", attach},
		{"/p/VAQ/new", "f-body", "12", ""},
	} {
		r := c.Get(tc.path)
		if r.Status != 200 {
			t.Fatalf("%s: %d", tc.path, r.Status)
		}
		boxes := boxesByID(r.Body)
		tag, ok := boxes[tc.id]
		if !ok {
			t.Errorf("%s: no editor box #%s (have %v)", tc.path, tc.id, boxes)
			continue
		}
		if got := attr(tag, "data-rows"); got != tc.rows {
			t.Errorf("%s: data-rows %q, want %s", tc.path, got, tc.rows)
		}
		want := tc.attach
		if tc.path == "/p/VAQ/new" { // a draft's route (VAQ-6, AD-R13)
			if got := attr(tag, "data-attach-url"); !strings.HasPrefix(got, "/p/VAQ/drafts/") || !strings.HasSuffix(got, "/attachments") {
				t.Errorf("%s: data-attach-url %q", tc.path, got)
			}
			continue
		}
		if tc.path == "/t/VAQ-1?edit=plan" {
			want = attach // the plan takes uploads too (AD-R15)
		}
		if got := attr(tag, "data-attach-url"); got != want {
			t.Errorf("%s: data-attach-url %q, want %q", tc.path, got, want)
		}
		if got := attr(tag, "aria-labelledby"); got != tc.id+"-label" {
			t.Errorf("%s: aria-labelledby %q", tc.path, got)
		}
		if !strings.Contains(r.Body, `id="`+tc.id+`-label"`) {
			t.Errorf("%s: the label has no id %s-label", tc.path, tc.id)
		}
	}
	// A plain box (the project's description) is no editor.
	if r := c.Get("/p/VAQ/settings"); strings.Contains(r.Body, "data-editor") {
		t.Error("the settings page has an editor box")
	}
	r := c.Get("/inbox")
	if !strings.Contains(r.Body, `name="note"`) {
		t.Fatal("no note box on the inbox")
	}
	if strings.Contains(r.Body, "data-editor") {
		t.Error("an inbox note box is an editor")
	}
	// The attachments rows name their file and its size, for the editor's
	// file chips (AD-R7).
	if r := c.Upload("/t/VAQ-1/attachments", "notes.pdf", "application/pdf", []byte("%PDF-1.4 hello")); r.Status != 201 {
		t.Fatalf("upload %d: %s", r.Status, r.Body)
	} else if !regexp.MustCompile(`"size": ?14\b`).MatchString(r.Body) {
		t.Errorf("the upload's answer has no size: %s", r.Body)
	}
	if b := c.Get("/t/VAQ-1").Body; !regexp.MustCompile(`data-attachment-id="[0-9A-Z]{26}"[^>]*data-size="14"`).MatchString(b) {
		t.Error("the attachment row carries no data-attachment-id and data-size")
	}
}

// TestEditorScriptOnlyWhereUsed (AD-R6): the bundle is loaded, with the
// request's nonce, only by pages that draw an editor.
func TestEditorScriptOnlyWhereUsed(t *testing.T) {
	e := webtest.New(t)
	ctx := t.Context()
	p, err := e.Deps.Core.CreateProject(ctx, e.Deps.Actor.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.CreateTicket(ctx, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "One"}); err != nil {
		t.Fatal(err)
	}
	script := regexp.MustCompile(`<script src="/static/vendor/editor\.min\.js[^"]*" nonce="([^"]+)" defer></script>`)
	c := e.Client()
	for path, want := range map[string]bool{
		"/t/VAQ-1":       true,
		"/p/VAQ/new":     true,
		"/p/VAQ/board":   false,
		"/p/VAQ":         false,
		"/inbox":         false,
		"/admin":         false,
		"/admin/backups": false,
	} {
		r := c.Get(path)
		if r.Status != 200 {
			t.Fatalf("%s: %d", path, r.Status)
		}
		m := script.FindAllStringSubmatch(r.Body, -1)
		if want && len(m) != 1 {
			t.Errorf("%s: %d editor scripts, want 1", path, len(m))
			continue
		}
		if !want && (len(m) != 0 || strings.Contains(r.Body, "editor.min.js\" nonce")) {
			t.Errorf("%s loads the editor", path)
			continue
		}
		if want {
			csp := r.Header.Get("Content-Security-Policy")
			if !strings.Contains(csp, "'nonce-"+m[0][1]+"'") {
				t.Errorf("%s: the script's nonce %q isn't the page's (%s)", path, m[0][1], csp)
			}
		}
	}
}

// TestEditorSuggestScoping (AD-R9): every body box asks for suggestions
// with its own project first, the comment edit box included.
func TestEditorSuggestScoping(t *testing.T) {
	e := webtest.New(t)
	ctx := t.Context()
	if _, err := e.Deps.Core.CreateProject(ctx, e.Deps.Actor.ID, core.ProjectInput{Key: "VAQ", Name: "Vaquero"}); err != nil {
		t.Fatal(err)
	}
	p, err := e.Deps.Core.CreateProject(ctx, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := e.Deps.Core.CreateTicket(ctx, e.Deps.Actor.ID, p.ID, core.TicketInput{Title: "Boxes", Body: "Text."})
	if err != nil {
		t.Fatal(err)
	}
	cm, err := e.Deps.Core.AddComment(ctx, e.Deps.Actor.ID, tk.ID, "Hello.")
	if err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	for _, tc := range []struct{ path, id string }{
		{"/t/OTH-1?edit=description", "f-body"},
		{"/t/OTH-1?edit=plan", "plan-body"},
		{"/t/OTH-1", "comment-body"},
		{"/t/OTH-1?edit=" + cm.ID, "c-body-" + cm.ID},
		{"/p/OTH/new", "f-body"},
	} {
		tag, ok := boxesByID(c.Get(tc.path).Body)[tc.id]
		if !ok {
			t.Errorf("%s: no box #%s", tc.path, tc.id)
			continue
		}
		if got := attr(tag, "data-suggest-url"); got != "/suggest/tickets?project=OTH" {
			t.Errorf("%s: data-suggest-url %q", tc.path, got)
		}
	}
}
