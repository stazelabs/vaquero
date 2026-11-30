//go:build e2e

package e2e

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/domdebugger"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	cdppage "github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The Markdown editor (VAQ-6) over the ticket page's body boxes: images in
// place, uploads, the saved text, its keys and run V's machinery. Each
// runs at 375, 640, 768 and 1280 px, light and dark.

// eachSize runs body once per width and scheme, as its own subtest.
func eachSize(t *testing.T, body func(t *testing.T, w int64, sc string)) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, sc), func(t *testing.T) { body(t, w, sc) })
		}
	}
}

// openSized is open at width w, 900 tall, in scheme sc.
func openSized(t *testing.T, env *webtest.Env, w int64, sc string) *page {
	p := open(t, env, w, 900)
	p.scheme(sc)
	return p
}

// endChecks: the page never scrolls sideways, and a mounted editor draws
// its caret and selection in the theme's tokens, not CodeMirror's own.
func (p *page) endChecks(w int64) {
	p.t.Helper()
	if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
		p.t.Errorf("the page is %d px wide at %d px", sw, w)
	}
	type looks struct {
		Has                   bool
		Caret, Ink, Sel, Want string
	}
	l := eval[looks](p, `(function () {
		var c = document.querySelector(".vq-editor .cm-content");
		if (!c) { return {Has: false}; }
		var d = document.createElement("div");
		d.style.color = "var(--color-ink)";
		d.style.backgroundColor = "color-mix(in oklab, var(--color-accent) 25%, transparent)";
		document.body.appendChild(d);
		var s = getComputedStyle(d);
		var out = {Has: true, Caret: getComputedStyle(c).caretColor, Ink: s.color, Sel: getComputedStyle(c, "::selection").backgroundColor, Want: s.backgroundColor};
		d.remove();
		return out;
	})()`)
	if !l.Has {
		return
	}
	if l.Caret != l.Ink {
		p.t.Errorf("caret %s, want the ink token %s", l.Caret, l.Ink)
	}
	if l.Sel != l.Want {
		p.t.Errorf("selection %s, want the accent token's %s", l.Sel, l.Want)
	}
}

// mounted waits for the editor over the textarea sel.
func (p *page) mounted(sel string) {
	p.t.Helper()
	p.until(`(function () { var t = document.querySelector(` + js(sel) + `); return !!t && !!t.vqView && t.hidden; })()`)
}

// value is the textarea sel's value.
func (p *page) value(sel string) string {
	p.t.Helper()
	return eval[string](p, `document.querySelector(`+js(sel)+`).value`)
}

// pasteFile pastes one file into the editor over sel, at its cursor, the
// way a browser's paste of a copied file arrives: a ClipboardEvent whose
// DataTransfer holds the file and no text. bytes is a JavaScript
// expression for a Uint8Array.
func (p *page) pasteFile(sel, name, typ, bytes string) {
	p.t.Helper()
	eval[bool](p, `(function () {
		var ta = document.querySelector(`+js(sel)+`);
		var dt = new DataTransfer();
		dt.items.add(new File([`+bytes+`], `+js(name)+`, {type: `+js(typ)+`}));
		ta.vqView.contentDOM.dispatchEvent(new ClipboardEvent("paste", {clipboardData: dt, bubbles: true, cancelable: true}));
		return true;
	})()`)
}

// pasteText pastes plain text into the editor over sel.
func (p *page) pasteText(sel, text string) {
	p.t.Helper()
	eval[bool](p, `(function () {
		var ta = document.querySelector(`+js(sel)+`);
		var dt = new DataTransfer();
		dt.setData("text/plain", `+js(text)+`);
		ta.vqView.contentDOM.dispatchEvent(new ClipboardEvent("paste", {clipboardData: dt, bubbles: true, cancelable: true}));
		return true;
	})()`)
}

// bytesOf is data as a JavaScript Uint8Array expression.
func bytesOf(data []byte) string {
	return `Uint8Array.from(atob(` + js(base64.StdEncoding.EncodeToString(data)) + `), function (c) { return c.charCodeAt(0); })`
}

// chord presses Enter (or another named key) with modifier held.
func (p *page) chord(modifier kb.Modifier, key, code string, vk int64) {
	p.t.Helper()
	down := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeRawKeyDown, Key: key, Code: code, WindowsVirtualKeyCode: vk, Modifiers: int64(modifier)}
	up := down
	up.Type = input.DispatchKeyEventTypeKeyUp
	for _, ev := range []input.DispatchKeyEventParams{down, up} {
		if _, err := chromedp.Call(p.ctx, input.DispatchKeyEvent, ev); err != nil {
			p.t.Fatal(err)
		}
	}
}

// inEditor is the condition that the editor over sel holds a match for
// the selector inner.
func inEditor(sel, inner string) string {
	return `(function () { var t = document.querySelector(` + js(sel) + `); return !!t && !!t.vqView && !!t.vqView.dom.querySelector(` + js(inner) + `); })()`
}

// editorFixture is a ticket with a description and a comment of the
// owner's, on its own project.
func editorFixture(t *testing.T, key, body string) (*webtest.Env, *fixture, string) {
	env := webtest.New(t)
	f := newProject(t, env, key)
	tk := f.ticket("Edit me", "Todo", func(in *core.TicketInput) { in.Body = body })
	c, err := env.Deps.Core.AddComment(context.Background(), env.Deps.Actor.ID, tk.ID, "My comment.")
	if err != nil {
		t.Fatal(err)
	}
	return env, f, c.ID
}

// TestEditorPasteImageShowsInPlace (AD-R7, AD-R8): a PNG pasted into the
// description, the plan, the new comment and a comment being edited is
// uploaded, its Markdown goes in on a line of its own, and the image shows
// in the editor once the cursor leaves that line.
func TestEditorPasteImageShowsInPlace(t *testing.T) {
	img := bytesOf(galleryPNG(t, 40, 20))
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, cid := editorFixture(t, "IMG", "Text.")
		p := openSized(t, env, w, sc)
		p.goTo("/t/IMG-1")
		boxes := []struct{ name, tab, open, sel string }{
			{"description", `[role="tab"][data-tab="description"]`, `[data-desc-edit]`, `#ticket-desc textarea`},
			{"plan", `[role="tab"][data-tab="plan"]`, `[data-plan-edit]`, `#plan textarea`},
			{"new comment", `[role="tab"][data-tab="comments"]`, "", `#comment-body`},
			{"comment edit", `[role="tab"][data-tab="comments"]`, `#c-` + cid + ` [data-comment-edit]`, `#c-body-` + cid},
		}
		for _, b := range boxes {
			p.click(b.tab)
			if b.open != "" {
				p.click(b.open)
			}
			p.mounted(b.sel)
			p.typeInto(b.sel, "")
			name := strings.ReplaceAll(b.name, " ", "-") + ".png"
			p.pasteFile(b.sel, name, "image/png", img)
			p.until(`/(^|\n)!\[` + name + `\]\(\/attachments\/[0-9A-Z]{26}\/` + name + `\)$/.test(document.querySelector(` + js(b.sel) + `).value)`)
			// The cursor is on the image's line: its Markdown shows. A new
			// line below shows the image.
			if eval[bool](p, inEditor(b.sel, "img.vq-editor-img")) {
				t.Errorf("%s: the image shows under the cursor", b.name)
			}
			p.key(enter)
			p.until(inEditor(b.sel, `img.vq-editor-img[src^="/attachments/"]`))
			if v := p.value(b.sel); !strings.HasSuffix(v, "\n") || strings.Contains(v, "Uploading") {
				t.Errorf("%s: the box holds %q", b.name, v)
			}
			if alt := eval[string](p, `document.querySelector(`+js(b.sel)+`).vqView.dom.querySelector("img.vq-editor-img").alt`); alt != name {
				t.Errorf("%s: alt %q", b.name, alt)
			}
		}
		p.click(`[role="tab"][data-tab="description"]`)
		p.endChecks(w)
	})
}

// TestEditorCursorShowsMarkdown (AD-R7): arrowing onto an image's line
// shows its Markdown, arrowing off shows the image again; an image line in
// a fenced block stays text.
func TestEditorCursorShowsMarkdown(t *testing.T) {
	const md = "![pic.png](/attachments/01ARZ3NDEKTSV4RRFFQ69G5FAV/pic.png)"
	body := "Intro\n" + md + "\nAfter\n```\n" + md + "\n```\nEnd"
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "CUR", body)
		p := openSized(t, env, w, sc)
		p.goTo("/t/CUR-1")
		const sel = `#ticket-desc textarea`
		p.click(`[data-desc-edit]`)
		p.mounted(sel)
		count := `document.querySelector(` + js(sel) + `).vqView.dom.querySelectorAll("img.vq-editor-img").length`
		p.until(count + ` === 1`)
		fence := `Array.prototype.some.call(document.querySelector(` + js(sel) + `).vqView.dom.querySelectorAll(".cm-line"), function (l) { return l.textContent === ` + js(md) + `; })`
		if !eval[bool](p, fence) {
			t.Fatal("the image line in the fence isn't text")
		}
		eval[bool](p, `(window.vqFocusBox(document.querySelector(`+js(sel)+`), 0), true)`)
		line := `(function () { var v = document.querySelector(` + js(sel) + `).vqView; return v.state.doc.lineAt(v.state.selection.main.head).number; })()`
		p.key(kb.ArrowDown)
		p.until(count + ` === 0 && ` + line + ` === 2`)
		// The Markdown wraps at a narrow width: down again until the cursor
		// is on the next line.
		for i := 0; i < 8 && eval[int](p, line) == 2; i++ {
			p.key(kb.ArrowDown)
		}
		p.until(count + ` === 1 && ` + line + ` === 3`)
		if p.value(sel) != body {
			t.Fatalf("moving the cursor changed the text: %q", p.value(sel))
		}
		p.endChecks(w)
	})
}

// TestEditorFileChip (AD-R7): a pasted PDF shows as a chip with its name
// and size.
func TestEditorFileChip(t *testing.T) {
	pdf := bytesOf(append([]byte("%PDF-1.4\n"), make([]byte, 3000)...))
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "CHP", "")
		p := openSized(t, env, w, sc)
		p.goTo("/t/CHP-1")
		const sel = `#comment-body`
		p.mounted(sel)
		p.typeInto(sel, "See")
		p.pasteFile(sel, "notes.pdf", "application/pdf", pdf)
		p.until(`/\n\[notes\.pdf\]\(\/attachments\/[0-9A-Z]{26}\/notes\.pdf\)$/.test(document.querySelector(` + js(sel) + `).value)`)
		p.key(enter)
		p.until(inEditor(sel, ".vq-editor-chip"))
		chip := eval[string](p, `document.querySelector(`+js(sel)+`).vqView.dom.querySelector(".vq-editor-chip").textContent`)
		if !strings.Contains(chip, "notes.pdf") || !strings.Contains(chip, "3 KB") {
			t.Errorf("chip %q", chip)
		}
		if !eval[bool](p, inEditor(sel, ".vq-editor-chip svg")) {
			t.Error("the chip has no file glyph")
		}
		p.endChecks(w)
	})
}

// editorCorpus is typed key by key; crlf is pasted after it.
const (
	editorCorpus = "Trailing spaces   \n* one\n* two\n1. a\n1. b\n\nGiven a box\nWhen I type\nThen it stays\n\n```\n![x.png](/attachments/01ARZ3NDEKTSV4RRFFQ69G5FAV/x.png)\n```\n  indented line\n"
	editorCRLF   = "pasted one\r\npasted two\r\nend"
)

// typeText types s, Enter for each line break.
func (p *page) typeText(sel, s string) {
	p.t.Helper()
	p.typeInto(sel, strings.ReplaceAll(s, "\n", "\r"))
}

// TestEditorSavesExactText (Review focus 1): what is typed, and CRLF text
// pasted, is saved byte for byte (the pasted line breaks as the textarea
// would have them, \n), in the description and in a comment.
func TestEditorSavesExactText(t *testing.T) {
	want := editorCorpus + strings.ReplaceAll(editorCRLF, "\r\n", "\n")
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "TXT", "")
		p := openSized(t, env, w, sc)
		p.goTo("/t/TXT-1")
		const desc = `#ticket-desc textarea`
		p.click(`[data-desc-edit]`)
		p.mounted(desc)
		p.typeText(desc, editorCorpus)
		p.pasteText(desc, editorCRLF)
		if got := p.value(desc); got != want {
			t.Fatalf("the box holds %q, want %q", got, want)
		}
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(`!document.querySelector("#ticket-desc textarea")`)
		if got := f.now(f.tickets[0].ID).Body; got != want {
			t.Errorf("saved %q, want %q", got, want)
		}
		const box = `#comment-body`
		p.mounted(box)
		p.typeText(box, editorCorpus)
		p.pasteText(box, editorCRLF)
		p.reloaded(func() { p.click(`#comments form:has(#comment-body) button[type="submit"]`) }, `true`)
		cs, err := env.DB.RQ.ListComments(context.Background(), f.tickets[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		// The comment form posts as a page, and a browser sends a
		// textarea's line breaks as CRLF in a form post, as the plain
		// textarea always has; the comment is stored as posted.
		if got := strings.ReplaceAll(cs[len(cs)-1].Body, "\r\n", "\n"); got != want {
			t.Errorf("comment saved %q, want %q", got, want)
		}
		p.endChecks(w)
	})
}

// TestEditorUploadTooLarge (Review focus 2): a 12 MB file is refused
// before any request.
func TestEditorUploadTooLarge(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "BIG", "Text.")
		p := openSized(t, env, w, sc)
		p.goTo("/t/BIG-1")
		const sel = `#ticket-desc textarea`
		p.click(`[data-desc-edit]`)
		p.mounted(sel)
		p.typeInto(sel, "")
		p.pasteFile(sel, "big.png", "image/png", `new Uint8Array(12 * 1048576)`)
		p.until(toastSays("Files can be at most 10 MB."))
		if n := p.srv.requests("POST /t/BIG-1/attachments"); n != 0 {
			t.Errorf("%d uploads sent", n)
		}
		if v := p.value(sel); v != "Text." || eval[bool](p, inEditor(sel, ".vq-editor-uploading")) {
			t.Errorf("the box holds %q", v)
		}
		p.endChecks(w)
	})
}

// TestEditorUploadFails (Review focus 2): a failed upload removes only its
// place; the toast says so and every typed character stays.
func TestEditorUploadFails(t *testing.T) {
	img := bytesOf(galleryPNG(t, 8, 8))
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "BAD", "")
		p := openSized(t, env, w, sc)
		p.srv.failWhen(func(r *http.Request) bool { return r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/attachments") })
		p.goTo("/t/BAD-1")
		const sel = `#ticket-desc textarea`
		p.click(`[data-desc-edit]`)
		p.mounted(sel)
		p.typeInto(sel, "keep me")
		p.pasteFile(sel, "a.png", "image/png", img)
		p.until(toastSays("The upload failed. Try again."))
		p.until(`!` + inEditor(sel, ".vq-editor-uploading"))
		p.typeInto(sel, "and this")
		if v := p.value(sel); v != "keep me\nand this" {
			t.Errorf("the box holds %q", v)
		}
		p.endChecks(w)
	})
}

// TestEditorSaveWhileUploading (Review focus 2): Save while a file is on
// its way is stopped with the toast and posts nothing; once the upload
// lands, its line is in and the save works.
func TestEditorSaveWhileUploading(t *testing.T) {
	img := bytesOf(galleryPNG(t, 8, 8))
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "HLD", "Text.")
		p := openSized(t, env, w, sc)
		p.goTo("/t/HLD-1")
		const sel = `#ticket-desc textarea`
		p.click(`[data-desc-edit]`)
		p.mounted(sel)
		release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/attachments") })
		p.typeInto(sel, "")
		p.pasteFile(sel, "held.png", "image/png", img)
		p.until(inEditor(sel, ".vq-editor-uploading"))
		if got := eval[string](p, `document.querySelector(`+js(sel)+`).vqView.dom.querySelector(".vq-editor-uploading").textContent`); got != "Uploading held.png…" {
			t.Errorf("placeholder %q", got)
		}
		if strings.Contains(p.value(sel), "Uploading") {
			t.Error("the placeholder is in the text")
		}
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(toastSays("Wait for the upload to finish."))
		p.chord(kb.ModifierMeta, "Enter", "Enter", 13)
		if n := p.srv.requests("POST /t/HLD-1/fields"); n != 0 {
			t.Fatalf("%d saves posted while uploading", n)
		}
		release()
		p.until(`/\n!\[held\.png\]/.test(document.querySelector(` + js(sel) + `).value)`)
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(`!document.querySelector("#ticket-desc textarea")`)
		if got := f.now(f.tickets[0].ID).Body; !strings.HasPrefix(got, "Text.\n![held.png](/attachments/") {
			t.Errorf("saved %q", got)
		}
		p.endChecks(w)
	})
}

// TestEditorKeys (AD-R11): Cmd+Enter saves the description and posts a
// new comment; Tab leaves the box; Escape in the new-comment box leaves it,
// and then g f goes to Focus.
func TestEditorKeys(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "KEY", "Text.")
		p := openSized(t, env, w, sc)
		p.goTo("/t/KEY-1")
		const desc = `#ticket-desc textarea`
		p.click(`[data-desc-edit]`)
		p.mounted(desc)
		p.typeInto(desc, " More.")
		p.chord(kb.ModifierMeta, "Enter", "Enter", 13)
		p.until(`!document.querySelector("#ticket-desc textarea")`)
		if got := f.now(f.tickets[0].ID).Body; got != "Text. More." {
			t.Errorf("saved %q", got)
		}

		const box = `#comment-body`
		p.mounted(box)
		p.typeInto(box, "a")
		p.key("\t")
		p.until(`!` + p.boxFocused(box))
		if v := p.value(box); v != "a" {
			t.Errorf("Tab typed into the box: %q", v)
		}
		p.typeInto(box, "b")
		p.key(escape)
		p.until(`!` + p.boxFocused(box) + ` && document.activeElement === document.body`)
		p.reloaded(func() {
			p.key("g")
			p.key("f")
		}, `location.pathname === "/p/KEY"`)

		p.goTo("/t/KEY-1")
		p.mounted(box)
		p.typeInto(box, "Sent by keys.")
		p.reloaded(func() { p.chord(kb.ModifierMeta, "Enter", "Enter", 13) }, `true`)
		cs, err := env.DB.RQ.ListComments(context.Background(), f.tickets[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := cs[len(cs)-1].Body; got != "Sent by keys." {
			t.Errorf("comment %q", got)
		}
		p.endChecks(w)
	})
}

// TestEditorKeepsVMachinery (Review focus 6): with the editor mounted, a
// chip saved moves the open description's version (carryVersion); e
// focuses the editor; an open plan editor holds #plan through a change.
func TestEditorKeepsVMachinery(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "MAC", "Text.")
		p := openSized(t, env, w, sc)
		p.goTo("/t/MAC-1")
		const desc = `#ticket-desc textarea`
		p.key("e")
		p.mounted(desc)
		p.until(p.boxFocused(desc) + ` && document.activeElement.matches(".cm-content")`)
		p.typeInto(desc, " Typed.")
		v0 := eval[string](p, `document.querySelector('[data-desc-form] input[name="version"]').value`)
		p.openDetails(`details[data-menu="field-priority"]`)
		p.click(`details[data-menu="field-priority"] button[value="2"]`)
		p.until(chip("priority") + ` === "High"`)
		p.until(`document.querySelector('[data-desc-form] input[name="version"]').value !== ` + js(v0))
		if v := p.value(desc); v != "Text. Typed." {
			t.Fatalf("the draft is %q", v)
		}
		// e again, from elsewhere, puts the cursor back in the editor.
		eval[bool](p, `(document.activeElement.blur(), true)`)
		p.key("e")
		p.until(p.boxFocused(desc))
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(`!document.querySelector("#ticket-desc textarea")`)
		if eval[bool](p, `!!document.getElementById("vq-toast") && document.getElementById("vq-toast").hasAttribute("data-sticky")`) {
			t.Errorf("an error toast: %s", eval[string](p, `document.getElementById("vq-toast").textContent`))
		}
		if got := f.now(f.tickets[0].ID); got.Body != "Text. Typed." || got.Priority != 2 {
			t.Errorf("saved %q priority %d", got.Body, got.Priority)
		}

		// The plan editor holds #plan through a live change.
		p.click(`[role="tab"][data-tab="plan"]`)
		p.click(`[data-plan-edit]`)
		const plan = `#plan textarea`
		p.mounted(plan)
		p.typeInto(plan, "My plan.")
		eval[bool](p, `(window.vqPlanView = document.querySelector("#plan textarea").vqView, true)`)
		if _, err := env.Deps.Core.AddComment(context.Background(), env.Deps.Actor.ID, f.tickets[0].ID, "Elsewhere."); err != nil {
			t.Fatal(err)
		}
		p.until(`document.getElementById("plan").hasAttribute("data-vq-deferred")`)
		if !eval[bool](p, `document.querySelector("#plan textarea").vqView === window.vqPlanView && document.querySelector("#plan textarea").value === "My plan."`) {
			t.Error("the refresh replaced the open plan editor")
		}
		p.endChecks(w)
	})
}

// TestEditorNoJS: with JavaScript off the description is today's textarea,
// and it saves.
func TestEditorNoJS(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "NJS", "Text.")
		p := openSized(t, env, w, sc)
		if _, err := chromedp.Call(p.ctx, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true}); err != nil {
			t.Fatal(err)
		}
		p.do(chromedp.Navigate(env.Server.URL + "/t/NJS-1?edit=description"))
		p.do(chromedp.WaitVisible(chromedp.CSS(`#ticket-desc textarea`)))
		p.do(chromedp.SendKeys(chromedp.CSS(`#ticket-desc textarea`), " Plain."))
		p.do(chromedp.Click(chromedp.CSS(`[data-desc-form] button[type="submit"]`), chromedp.NodeVisible))
		p.do(chromedp.WaitNotPresent(chromedp.CSS(`#ticket-desc textarea`)))
		// SendKeys types at the box's start.
		if got := f.now(f.tickets[0].ID).Body; got != " Plain.Text." {
			t.Errorf("saved %q", got)
		}
		if n := eval[int](p, `document.querySelectorAll(".cm-editor").length`); n != 0 {
			t.Errorf("%d editors without JavaScript", n)
		}
		p.endChecks(w)
	})
}

// TestEditorInQuickCreate (AB's quick create, AD-R6): over Focus, a page
// that loaded no editor, More fields' description gets the editor (the
// bundle loaded then, with the nonce); Cmd+Enter in it creates the ticket
// with the text as typed; Escape in it closes the dialog, the one open.
func TestEditorInQuickCreate(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f := shortcutsFixture(t)
		p := openSized(t, env, w, sc)
		p.goTo("/p/WEB")
		if eval[bool](p, `typeof window.vqCM !== "undefined"`) {
			t.Fatal("Focus loaded the editor")
		}
		open := func() {
			p.key("c")
			p.until(createOpen)
			p.click(`[data-create-more]`)
			p.mounted("#qc-body")
		}
		open()
		p.typeInto("#qc-title", "Quick")
		p.typeText("#qc-body", "Line one\n  two")
		p.chord(kb.ModifierMeta, "Enter", "Enter", 13)
		p.until(createShut)
		tk, err := env.DB.RQ.GetTicketByNumber(context.Background(), gen.GetTicketByNumberParams{ProjectID: f.project.ID, Number: 4})
		if err != nil {
			t.Fatal(err)
		}
		if tk.Body != "Line one\n  two" {
			t.Errorf("created with %q", tk.Body)
		}
		open()
		p.typeInto("#qc-body", "x")
		p.key(escape)
		p.until(createShut)
		if n := eval[int](p, `document.querySelectorAll("dialog[open]").length`); n != 0 {
			t.Errorf("%d dialogs open", n)
		}
		p.endChecks(w)
	})
}

// suggestTop is the first suggestion's text (key, then title), "" when no
// list is open.
const suggestTop = `(function () { var li = document.querySelector(".vq-editor .cm-tooltip-autocomplete li"); return li ? li.textContent : ""; })()`

// TestEditorSuggestsTickets (AD-R9, AD-R10): typing a key's prefix lists
// tickets, Enter puts in the plain key, "UTF-8" opens nothing, Escape closes
// the list and keeps the box, and the list stays inside the viewport.
func TestEditorSuggestsTickets(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "SUG", "Text.")
		for i := 2; i <= 12; i++ {
			f.ticket(fmt.Sprintf("Filler %d", i), "Todo")
		}
		p := openSized(t, env, w, sc)
		p.goTo("/t/SUG-1")
		const box = `#comment-body`
		p.mounted(box)

		p.typeInto(box, "See SUG-1")
		p.until(`/^SUG-1\s*Edit me/.test(` + suggestTop + `)`)
		in := eval[bool](p, `(function () {
			var r = document.querySelector(".vq-editor .cm-tooltip-autocomplete").getBoundingClientRect();
			return r.left >= 0 && r.right <= window.innerWidth;
		})()`)
		if !in {
			t.Errorf("the list is outside the viewport at %d px", w)
		}
		// Choosing by click: CodeMirror's click is not held back for a
		// typist who hasn't seen the list yet, as its keys are.
		p.click(`.vq-editor .cm-tooltip-autocomplete li`)
		p.until(suggestTop + ` === ""`)
		if got := p.value(box); got != "See SUG-1" {
			t.Errorf("the box holds %q", got)
		}
		p.reloaded(func() { p.chord(kb.ModifierMeta, "Enter", "Enter", 13) }, `true`)
		p.until(`!!document.querySelector('#comments a[href="/t/SUG-1"]')`)

		// Not a key of any project: the answer is empty, the list stays shut.
		p.mounted(box)
		eval[bool](p, `(function () {
			var of = window.fetch;
			window.vqSugDone = false;
			window.fetch = function () {
				var pr = of.apply(this, arguments);
				pr.then(function (r) { return r.clone().json(); }).then(function () { setTimeout(function () { window.vqSugDone = true; }, 50); });
				return pr;
			};
			return true;
		})()`)
		p.typeInto(box, "UTF-8")
		p.until(`window.vqSugDone`)
		if got := eval[string](p, suggestTop); got != "" {
			t.Errorf("UTF-8 opened %q", got)
		}
		for range 5 {
			p.key(kb.Backspace)
		}

		// Escape closes the list and the box keeps its focus and text.
		p.typeInto(box, "SUG-")
		p.until(`/^SUG-/.test(` + suggestTop + `)`)
		p.key(escape)
		p.until(suggestTop + ` === ""`)
		if !eval[bool](p, p.boxFocused(box)) {
			t.Error("Escape left the box")
		}
		if got := p.value(box); got != "SUG-" {
			t.Errorf("the box holds %q", got)
		}
		p.endChecks(w)
	})
}

// listeners is how many event listeners the expression's object (window,
// document) has, as DevTools counts them.
func (p *page) listeners(expr string) int {
	p.t.Helper()
	obj, err := chromedp.Call(p.ctx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{Expression: expr})
	if err != nil || obj.Result == nil {
		p.t.Fatalf("evaluate %s: %v", expr, err)
	}
	ls, err := chromedp.Call(p.ctx, domdebugger.GetEventListeners, domdebugger.GetEventListenersParams{ObjectID: obj.Result.ObjectID})
	if err != nil {
		p.t.Fatalf("listeners of %s: %v", expr, err)
	}
	return len(ls.Listeners)
}

// TestEditorQuickCreateNoLeak (fix round 1): quick create's More fields
// cleared on a reopen destroys the editor in them; one editor is left, and
// the window's and document's listeners don't grow.
func TestEditorQuickCreateNoLeak(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _ := shortcutsFixture(t)
		p := openSized(t, env, w, sc)
		p.goTo("/p/WEB")
		cycle := func() {
			p.key("c")
			p.until(createOpen)
			p.click(`[data-create-more]`)
			p.mounted("#qc-body")
			p.typeInto("#qc-body", "x")
			p.key(escape)
			p.until(createShut)
		}
		cycle()
		eval[bool](p, `(window.vqOldBox = document.getElementById("qc-body"), true)`)
		win, doc := p.listeners("window"), p.listeners("document")
		for range 3 {
			cycle()
		}
		if n := eval[int](p, `document.querySelectorAll(".cm-editor").length`); n != 1 {
			t.Errorf("%d editors on the page", n)
		}
		if eval[bool](p, `!!window.vqOldBox.vqView`) {
			t.Error("the cleared box's editor wasn't destroyed")
		}
		if got := p.listeners("window"); got != win {
			t.Errorf("window listeners %d, then %d", win, got)
		}
		if got := p.listeners("document"); got != doc {
			t.Errorf("document listeners %d, then %d", doc, got)
		}
		p.endChecks(w)
	})
}

// TestEditorRequiredBoxSubmits (fix round 1): a required box under an
// editor doesn't block its form's submit (a hidden required textarea
// can't be focused to show its message); the content element says it is
// required.
func TestEditorRequiredBoxSubmits(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "REQ", "")
		p := openSized(t, env, w, sc)
		p.goTo("/t/REQ-1")
		p.mounted("#comment-body")
		eval[bool](p, `(function () {
			var f = document.createElement("form");
			f.id = "req-form";
			var ta = document.createElement("textarea");
			ta.id = "req-box";
			ta.name = "body";
			ta.required = true;
			ta.setAttribute("data-editor", document.getElementById("comment-body").getAttribute("data-editor"));
			f.appendChild(ta);
			f.addEventListener("submit", function (ev) { ev.preventDefault(); window.vqReqSubmitted = true; });
			document.querySelector("main").appendChild(f);
			f.dispatchEvent(new CustomEvent("htmx:load", {bubbles: true}));
			return true;
		})()`)
		p.mounted("#req-box")
		if !eval[bool](p, `document.querySelector("#req-box").vqView.contentDOM.getAttribute("aria-required") === "true"`) {
			t.Error("the editor doesn't say it is required")
		}
		// Empty: the server decides what an empty body means.
		eval[bool](p, `(document.getElementById("req-form").requestSubmit(), true)`)
		p.until(`window.vqReqSubmitted === true`)
		p.endChecks(w)
	})
}

// TestEditorBundleFails (fix round 1): when the editor bundle doesn't load
// on demand, quick create's description stays a textarea that takes text;
// the next box tries the load again, and mounts.
func TestEditorBundleFails(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _ := shortcutsFixture(t)
		// The bundle's connection drops, as an unreachable server's would.
		var drop atomic.Bool
		drop.Store(true)
		env.Wrap(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if drop.Load() && strings.HasSuffix(r.URL.Path, "/editor.min.js") {
					if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
						c.Close()
						return
					}
				}
				next.ServeHTTP(w, r)
			})
		})
		p := openSized(t, env, w, sc)
		p.goTo("/p/WEB")
		p.key("c")
		p.until(createOpen)
		p.click(`[data-create-more]`)
		p.until(`!!document.getElementById("qc-body")`)
		p.do(focus("#qc-body"))
		p.key("plain")
		if v := p.value("#qc-body"); v != "plain" || eval[bool](p, `document.getElementById("qc-body").hidden`) {
			t.Fatalf("the box holds %q", v)
		}
		drop.Store(false)
		p.key(escape)
		p.until(createShut)
		p.key("c")
		p.until(createOpen)
		p.click(`[data-create-more]`)
		p.mounted("#qc-body")
		p.endChecks(w)
	})
}

// TestEditorTakesOverTheBox (fix round 1): quick create's description
// takes text before the bundle has loaded; once the editor mounts it
// holds that text, the focus and the cursor where it was.
func TestEditorTakesOverTheBox(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _ := shortcutsFixture(t)
		p := openSized(t, env, w, sc)
		release := p.srv.holdWhen(t, func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/editor.min.js") })
		p.goTo("/p/WEB")
		p.key("c")
		p.until(createOpen)
		p.click(`[data-create-more]`)
		p.until(`!!document.getElementById("qc-body")`)
		p.do(focus("#qc-body"))
		p.key("ab")
		eval[bool](p, `(document.getElementById("qc-body").setSelectionRange(1, 1), true)`)
		release()
		p.mounted("#qc-body")
		p.until(p.boxFocused("#qc-body") + ` && document.activeElement.matches(".cm-content")`)
		p.key("X")
		if v := p.value("#qc-body"); v != "aXb" {
			t.Errorf("the box holds %q", v)
		}
		p.endChecks(w)
	})
}

// TestEditorSuggestKeys (AD-R9, AD-R11): Enter and Tab choose the suggestion
// and insert only the key. CodeMirror holds both back for 75 ms after a list
// opens, so these pages set the delay to 0 through the flag app.js reads.
func TestEditorSuggestKeys(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "SUG", "Text.")
		p := openSized(t, env, w, sc)
		if _, err := chromedp.Call(p.ctx, cdppage.AddScriptToEvaluateOnNewDocument, cdppage.AddScriptToEvaluateOnNewDocumentParams{Source: "window.vqInteractionDelay = 0"}); err != nil {
			t.Fatal(err)
		}
		p.goTo("/t/SUG-1")
		const box = `#comment-body`
		p.mounted(box)
		p.typeInto(box, "SUG-1")
		p.until(`/^SUG-1\s*Edit me/.test(` + suggestTop + `)`)
		p.key("\r")
		p.until(suggestTop + ` === ""`)
		if got := p.value(box); got != "SUG-1" {
			t.Errorf("Enter: the box holds %q", got)
		}
		p.typeInto(box, " and SUG-")
		p.until(`/^SUG-/.test(` + suggestTop + `)`)
		p.key("\t")
		p.until(suggestTop + ` === ""`)
		got := p.value(box)
		if !strings.HasPrefix(got, "SUG-1 and SUG-") || strings.ContainsAny(got, "\t\n") {
			t.Errorf("Tab: the box holds %q", got)
		}
		p.endChecks(w)
	})
}

// TestNewTicketPasteImage (VAQ-6, AD-R13, AD-R17): a PNG pasted into the
// new-ticket form shows in the editor, and creating the ticket attaches it:
// the description shows the image, the Attachments list has the file and
// History says "with 1 file". A second tab pasting at the same time keeps
// its own file apart (Review focus 4).
func TestNewTicketPasteImage(t *testing.T) {
	img := bytesOf(galleryPNG(t, 40, 20))
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env := webtest.New(t)
		newProject(t, env, "NEW")
		const sel = `#f-body`
		paste := func(p *page, name string) {
			p.goTo("/p/NEW/new")
			p.mounted(sel)
			p.typeInto(sel, "")
			p.pasteFile(sel, name, "image/png", img)
			p.until(`/(^|\n)!\[` + name + `\]\(\/attachments\/[0-9A-Z]{26}\/` + name + `\)$/.test(document.querySelector(` + js(sel) + `).value)`)
			p.key(enter)
			p.until(inEditor(sel, `img.vq-editor-img[src^="/attachments/"]`))
			p.typeInto(`#f-title`, "Pasted "+name)
		}
		create := func(p *page, n string) {
			p.reloaded(func() { p.click(`main form button[type="submit"]`) }, `location.pathname === "/t/NEW-`+n+`"`)
		}
		p1 := openSized(t, env, w, sc)
		p2 := openSized(t, env, w, sc)
		paste(p1, "one.png")
		paste(p2, "two.png")
		d1 := eval[string](p1, `document.querySelector('input[name="draft"]').value`)
		d2 := eval[string](p2, `document.querySelector('input[name="draft"]').value`)
		if d1 == d2 || d1 == "" {
			t.Fatalf("drafts %q %q", d1, d2)
		}
		p1.endChecks(w)
		create(p1, "1")
		create(p2, "2")
		for _, c := range []struct {
			p           *page
			have, avoid string
		}{{p1, "one.png", "two.png"}, {p2, "two.png", "one.png"}} {
			c.p.until(`!!document.querySelector('#ticket-desc img[src^="/attachments/"]')`)
			att := eval[string](c.p, `document.querySelector("#attachments").textContent`)
			if !strings.Contains(att, c.have) || strings.Contains(att, c.avoid) {
				t.Errorf("attachments of the %s ticket: %q", c.have, att)
			}
			c.p.click(`[role="tab"][data-tab="history"]`)
			c.p.until(`/created NEW-\d+ Pasted ` + c.have + ` with 1 file/.test(document.body.textContent)`)
			c.p.endChecks(w)
		}
	})
}

// press and lift are a mouse button's two halves at x, y, sent apart.
func (p *page) press(x, y float64, typ input.DispatchMouseEventType) {
	p.t.Helper()
	if _, err := chromedp.Call(p.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
		Type: typ, X: x, Y: y, Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1,
	}); err != nil {
		p.t.Fatal(err)
	}
}

// TestE2EPressHoldsLiveSwaps (fix round 2): a live part's refresh that
// comes back while a button is held down anywhere on the page waits until
// it is let go. Swapped in between press and release, it moved the page
// under the pointer, the release landed elsewhere and the click was lost:
// a comment's Edit pressed as the attachments above it refreshed opened
// nothing (TestEditorPasteImageShowsInPlace's comment edit).
func TestE2EPressHoldsLiveSwaps(t *testing.T) {
	img := galleryPNG(t, 40, 20)
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, cid := editorFixture(t, "PRS", "Text.")
		p := openSized(t, env, w, sc)
		noStream(p)
		p.goTo("/t/PRS-1")
		p.click(`[role="tab"][data-tab="comments"]`)
		edit := `#c-` + cid + ` [data-comment-edit]`
		eval[bool](p, `(document.querySelector(`+js(edit)+`).scrollIntoView({block: "center"}), true)`)
		// The attachments grow by a gallery while their refresh is held.
		for i := range 3 {
			if r := env.Client().Upload("/t/PRS-1/attachments", fmt.Sprintf("g%d.png", i), "image/png", img); r.Status != 201 {
				t.Fatalf("upload %d", r.Status)
			}
		}
		release := p.srv.holdWhen(t, func(r *http.Request) bool {
			return r.Method == "GET" && r.URL.Path == "/t/PRS-1" && r.Header.Get("HX-Request") == "true"
		})
		eval[bool](p, `(htmx.trigger(document.getElementById("attachments"), "vq:change"), true)`)
		p.until(inFlight(`document.getElementById("attachments")`))
		r := p.rect(edit)
		p.press(r.cx(), r.Top+r.Height/2, input.DispatchMouseEventTypeMousePressed)
		release()
		p.until(`!` + inFlight(`document.getElementById("attachments")`))
		p.press(r.cx(), r.Top+r.Height/2, input.DispatchMouseEventTypeMouseReleased)
		p.mounted(`#c-body-` + cid)
		// Let go, the held refresh lands.
		p.until(`!!document.querySelector("#attachments [data-gallery]")`)
		p.endChecks(w)
	})
}

// TestEditorPastedImageArrivesLoaded (fix round 2): a pasted image's
// Markdown goes in once the image itself has loaded, so its line is drawn
// at its full height and nothing moves after. Put in first, the image
// loaded a moment later and grew the box, and the editor scrolled the
// page to keep the cursor's line still: a click on the comment Edit just
// above the box, made in that moment, landed where the link had been
// (TestEditorPasteImageShowsInPlace's comment edit, 3 in 10).
func TestEditorPastedImageArrivesLoaded(t *testing.T) {
	img := bytesOf(galleryPNG(t, 40, 200))
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "LDD", "")
		p := openSized(t, env, w, sc)
		p.goTo("/t/LDD-1")
		const sel = `#comment-body`
		p.mounted(sel)
		var asked atomic.Int32
		release := p.srv.holdWhen(t, func(r *http.Request) bool {
			if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/attachments/") {
				asked.Add(1)
				return true
			}
			return false
		})
		p.typeInto(sel, "")
		p.pasteFile(sel, "tall.png", "image/png", img)
		p.srv.waitRequests(t, "POST /t/LDD-1/attachments", 0)
		p.until(`!!document.querySelector(` + js(sel) + `)`) // a round trip, for the answer to land
		for deadline := time.Now().Add(wait); asked.Load() == 0; {
			if time.Now().After(deadline) {
				t.Fatal("the image was never asked for")
			}
			if v := p.value(sel); strings.Contains(v, "![tall.png]") {
				t.Fatalf("the Markdown went in before its image loaded: %q", v)
			}
		}
		if v := p.value(sel); strings.Contains(v, "![tall.png]") || !eval[bool](p, inEditor(sel, ".vq-editor-uploading")) {
			t.Fatalf("the Markdown went in before its image loaded: %q", v)
		}
		release()
		p.until(`/!\[tall\.png\]/.test(document.querySelector(` + js(sel) + `).value)`)
		p.key(enter)
		if !eval[bool](p, `(function () { var i = document.querySelector(`+js(sel)+`).vqView.dom.querySelector("img.vq-editor-img"); return !!i && i.complete && i.naturalHeight === 200; })()`) {
			t.Error("the image in place wasn't loaded when it was drawn")
		}
		p.endChecks(w)
	})
}
