//go:build e2e

package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"runtime"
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
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The Markdown editor (VAQ-6) over the ticket page's body boxes: images in
// place, uploads, the saved text, its keys and run V's machinery.
//
// A test of behaviour (keys, saves, uploads) runs through eachSize, at 1280
// px light only; a test whose point is layout or theme (it asserts a width,
// a position in the viewport, or what a narrow page or dark scheme draws)
// runs through eachLayout, at 375, 640, 768 and 1280 px, light and dark.
// VQ_E2E_ALL_SIZES=1 runs every eachSize test at all eight too; the
// quality gate workflow (CI and releases) sets it (VAQ-317).

// allSizes is VQ_E2E_ALL_SIZES=1.
var allSizes = os.Getenv("VQ_E2E_ALL_SIZES") == "1"

// eachSize runs body at 1280 px light, as the subtest 1280-light, or at
// every width and scheme with VQ_E2E_ALL_SIZES=1.
func eachSize(t *testing.T, body func(t *testing.T, w int64, sc string)) {
	if allSizes {
		eachLayout(t, body)
		return
	}
	t.Run("1280-light", func(t *testing.T) { body(t, 1280, "light") })
}

// eachLayout runs body once per width and scheme, as its own subtest.
func eachLayout(t *testing.T, body func(t *testing.T, w int64, sc string)) {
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

// modKey is the editor's Mod: CodeMirror reads "Mod-Enter" as Cmd on macOS
// and Ctrl everywhere else, so a test that saves with the chord sends the
// key of the platform Chrome runs on (the same machine as the test).
var modKey = func() kb.Modifier {
	if runtime.GOOS == "darwin" {
		return kb.ModifierMeta
	}
	return kb.ModifierCtrl
}()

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
// in the editor once the cursor leaves that line. At every size: the one
// test of the images in place in all four boxes, at phone width and dark.
func TestEditorPasteImageShowsInPlace(t *testing.T) {
	img := bytesOf(galleryPNG(t, 40, 20))
	eachLayout(t, func(t *testing.T, w int64, sc string) {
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

// TestEditorTwoImagesTwoLines (AD-R8, AD-R43): two images dropped
// together, and two pasted one after the other before the first is in,
// each go in on a line of their own, in the order they came, and both
// show in place; the saved text is the same.
func TestEditorTwoImagesTwoLines(t *testing.T) {
	img := bytesOf(galleryPNG(t, 40, 20))
	const sel = `#ticket-desc textarea`
	file := func(name string) string {
		return `new File([` + img + `], ` + js(name) + `, {type: "image/png"})`
	}
	ways := []struct {
		name string
		send string // JavaScript run with ta, its view v and its content c
	}{
		{"drop", `var dt = new DataTransfer();
			dt.items.add(` + file("a.png") + `);
			dt.items.add(` + file("b.png") + `);
			var r = v.coordsAtPos(v.state.doc.length);
			c.dispatchEvent(new DragEvent("drop", {dataTransfer: dt, clientX: r.left, clientY: (r.top + r.bottom) / 2, bubbles: true, cancelable: true}));`},
		{"paste twice", `["a.png", "b.png"].forEach(function (n) {
				var dt = new DataTransfer();
				dt.items.add(new File([` + img + `], n, {type: "image/png"}));
				c.dispatchEvent(new ClipboardEvent("paste", {clipboardData: dt, bubbles: true, cancelable: true}));
			});`},
	}
	for _, way := range ways {
		t.Run(strings.ReplaceAll(way.name, " ", "-"), func(t *testing.T) {
			eachSize(t, func(t *testing.T, w int64, sc string) {
				env, f, _ := editorFixture(t, "TWO", "Text.")
				p := openSized(t, env, w, sc)
				p.goTo("/t/TWO-1")
				p.click(`[data-desc-edit]`)
				p.mounted(sel)
				p.typeInto(sel, "")
				eval[bool](p, `(function () {
					var ta = document.querySelector(`+js(sel)+`), v = ta.vqView, c = v.contentDOM;
					`+way.send+`
					return true;
				})()`)
				p.until(`(function () { var t = document.querySelector(` + js(sel) + `); return t.vqUploads === 0 && /b\.png\)/.test(t.value) && /a\.png\)/.test(t.value); })()`)
				lines := `^Text\.\n!\[a\.png\]\(/attachments/[0-9A-Z]{26}/a\.png\)\n!\[b\.png\]\(/attachments/[0-9A-Z]{26}/b\.png\)$`
				if v := p.value(sel); !regexp.MustCompile(lines).MatchString(v) {
					t.Fatalf("the box holds %q", v)
				}
				// The cursor off both lines: both images show.
				eval[bool](p, `(window.vqFocusBox(document.querySelector(`+js(sel)+`), 0), true)`)
				p.until(`document.querySelector(` + js(sel) + `).vqView.dom.querySelectorAll('img.vq-editor-img[src^="/attachments/"]').length === 2`)
				alts := eval[string](p, `Array.prototype.map.call(document.querySelector(`+js(sel)+`).vqView.dom.querySelectorAll("img.vq-editor-img"), function (i) { return i.alt; }).join(",")`)
				if alts != "a.png,b.png" {
					t.Errorf("images shown %q", alts)
				}
				p.click(`[data-desc-form] button[type="submit"]`)
				p.until(`!document.querySelector("#ticket-desc textarea")`)
				if got := f.now(f.tickets[0].ID).Body; !regexp.MustCompile(lines).MatchString(got) {
					t.Errorf("saved %q", got)
				}
				p.endChecks(w)
			})
		})
	}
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
// and size. At every size: the chip must fit a phone's width.
func TestEditorFileChip(t *testing.T) {
	pdf := bytesOf(append([]byte("%PDF-1.4\n"), make([]byte, 3000)...))
	eachLayout(t, func(t *testing.T, w int64, sc string) {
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
		p.chord(modKey, "Enter", "Enter", 13)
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
		p.chord(modKey, "Enter", "Enter", 13)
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
		p.reloaded(func() { p.chord(modKey, "Enter", "Enter", 13) }, `true`)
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
// with the text as typed; Escape in it closes the dialog, the one open. At
// every size: the editor inside the dialog, at phone width and dark.
func TestEditorInQuickCreate(t *testing.T) {
	eachLayout(t, func(t *testing.T, w int64, sc string) {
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
		p.chord(modKey, "Enter", "Enter", 13)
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
// the list and keeps the box, and the list stays inside the viewport. At
// every size: the viewport check is its point.
func TestEditorSuggestsTickets(t *testing.T) {
	eachLayout(t, func(t *testing.T, w int64, sc string) {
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
		p.reloaded(func() { p.chord(modKey, "Enter", "Enter", 13) }, `true`)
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
// its own file apart (Review focus 4). At every size: the new-ticket
// page's editor, at phone width and dark.
func TestNewTicketPasteImage(t *testing.T) {
	img := bytesOf(galleryPNG(t, 40, 20))
	eachLayout(t, func(t *testing.T, w int64, sc string) {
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
			c.p.until(`/created NEW-\d+ with 1 file/.test(document.body.textContent)`)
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

// TestE2EContextMenuLetsGo: a right-button press that opens the context
// menu, with no release after it, holds nothing: a live part's refresh
// still lands.
func TestE2EContextMenuLetsGo(t *testing.T) {
	img := galleryPNG(t, 40, 20)
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _, _ := editorFixture(t, "CTX", "Text.")
		p := openSized(t, env, w, sc)
		noStream(p)
		p.goTo("/t/CTX-1")
		eval[bool](p, `(window.vqMenus = 0, document.addEventListener("contextmenu", function () { window.vqMenus++; }), true)`)
		r := p.rect(`#ticket-desc`)
		if _, err := chromedp.Call(p.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: input.DispatchMouseEventTypeMousePressed, X: r.cx(), Y: r.Top + r.Height/2, Button: input.MouseButtonRight, Buttons: 2, ClickCount: 1,
		}); err != nil {
			t.Fatal(err)
		}
		p.until(`window.vqMenus > 0`)
		for i := range 3 {
			if r := env.Client().Upload("/t/CTX-1/attachments", fmt.Sprintf("g%d.png", i), "image/png", img); r.Status != 201 {
				t.Fatalf("upload %d", r.Status)
			}
		}
		eval[bool](p, `(htmx.trigger(document.getElementById("attachments"), "vq:change"), true)`)
		p.until(`!!document.querySelector("#attachments [data-gallery]")`)
		p.endChecks(w)
	})
}

// TestEditorPastedImageArrivesLoaded (fix round 2, AD-R43): a pasted
// image's Markdown goes in only once the image itself has loaded. While
// the image's request is held the box keeps its uploading place and no
// Markdown; let go, the Markdown is in and the image in the editor is
// already at its full height, so nothing grows after it is drawn.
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

// Click to edit (AD-R14).

// wordRect is the box of the first occurrence of word in the text under
// sel, scrolled to the middle of the viewport first.
func (p *page) wordRect(sel, word string) rect {
	p.t.Helper()
	eval[bool](p, `(document.querySelector(`+js(sel)+`).scrollIntoView({block: "center"}), true)`)
	p.framed()
	r := eval[*rect](p, `(function () {
		var root = document.querySelector(`+js(sel)+`);
		var w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
		for (var n = w.nextNode(); n; n = w.nextNode()) {
			var i = n.data.indexOf(`+js(word)+`);
			if (i >= 0) {
				var g = document.createRange();
				g.setStart(n, i);
				g.setEnd(n, i + `+fmt.Sprint(len(word))+`);
				var b = g.getBoundingClientRect();
				return {Left: b.left, Top: b.top, Right: b.right, Bottom: b.bottom, Width: b.width, Height: b.height};
			}
		}
		return null;
	})()`)
	if r == nil {
		p.t.Fatalf("no %q in %s", word, sel)
	}
	return *r
}

// clickWord clicks the middle of word in the text under sel.
func (p *page) clickWord(sel, word string) {
	p.t.Helper()
	r := p.wordRect(sel, word)
	p.do(clickAt(r.cx(), r.Top+r.Height/2))
}

// mouse sends one mouse event at x, y with the left button.
func (p *page) mouseAt(typ input.DispatchMouseEventType, x, y float64, buttons, mods int64) {
	p.t.Helper()
	if _, err := chromedp.Call(p.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
		Type: typ, X: x, Y: y, Button: input.MouseButtonLeft, Buttons: buttons, ClickCount: 1, Modifiers: mods,
	}); err != nil {
		p.t.Fatal(err)
	}
}

// watchEdits counts, from now, the htmx requests for an editor (an Edit
// control's ?edit= or /edit address): window.vqEditAsks.
func (p *page) watchEdits() {
	p.t.Helper()
	eval[bool](p, `(function () {
		window.vqEditAsks = 0;
		if (!window.vqEditsWatched) {
			window.vqEditsWatched = true;
			document.addEventListener("htmx:beforeRequest", function (e) {
				var path = (e.detail && e.detail.pathInfo && e.detail.pathInfo.requestPath) || "";
				if (/edit/.test(path)) { window.vqEditAsks++; }
			});
		}
		return true;
	})()`)
}

// openedNothing checks, once the page has drawn the click, that no editor
// was asked for and none is open.
func (p *page) openedNothing(what string) {
	p.t.Helper()
	p.framed()
	if n := eval[int](p, `window.vqEditAsks`); n != 0 {
		p.t.Errorf("%s asked for an editor %d times", what, n)
	}
	if eval[bool](p, `!!document.querySelector("#ticket-desc textarea, #ticket-talk li textarea")`) {
		p.t.Errorf("%s opened an editor", what)
	}
}

// head is the condition-free read of the editor over sel's cursor.
func (p *page) head(sel string) int {
	p.t.Helper()
	return eval[int](p, `document.querySelector(`+js(sel)+`).vqView.state.selection.main.head`)
}

// TestClickToEditDescription (AD-R14): a click on a word of the rendered
// description opens the editor with the cursor in that word, the match
// nearest the click's place in the text when the words repeat; what is
// typed there saves with Cmd+Enter, in place.
func TestClickToEditDescription(t *testing.T) {
	const body = "Repeat me.\n\nSecond paragraph has the target word.\n\nRepeat me."
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "CTE", body)
		p := openSized(t, env, w, sc)
		p.goTo("/t/CTE-1")
		eval[bool](p, `(window.vqStayed = true, true)`)
		const desc = `#ticket-desc textarea`
		const text = `#ticket-desc [data-click-edit]`

		// The third paragraph's "Repeat": the cursor is in the last line.
		p.clickWord(text+` p:nth-of-type(3)`, "Repeat")
		p.mounted(desc)
		p.until(p.boxFocused(desc))
		if h, at := p.head(desc), strings.LastIndex(body, "Repeat"); h < at || h > at+len("Repeat") {
			t.Errorf("the cursor is at %d, want in the last Repeat at %d", h, at)
		}
		p.key(escape) // nothing typed: closes at once
		p.until(`!document.querySelector("#ticket-desc textarea") && !!document.querySelector(` + js(text) + `)`)

		p.clickWord(text+` p:nth-of-type(2)`, "target")
		p.mounted(desc)
		p.until(p.boxFocused(desc))
		at := strings.Index(body, "target")
		h := p.head(desc)
		if h < at || h > at+len("target") {
			t.Fatalf("the cursor is at %d, want in target at %d", h, at)
		}
		p.key("X")
		p.chord(modKey, "Enter", "Enter", 13)
		want := body[:h] + "X" + body[h:]
		p.until(`!document.querySelector("#ticket-desc textarea") && document.querySelector(` + js(text) + `).textContent.indexOf(` + js(want[strings.Index(want, "Second"):strings.Index(want, "word.")]) + `) >= 0`)
		if got := f.now(f.tickets[0].ID).Body; got != want {
			t.Errorf("saved %q, want %q", got, want)
		}
		if !eval[bool](p, `window.vqStayed === true`) {
			t.Error("the page reloaded")
		}
		p.endChecks(w)
	})
}

// TestClickToEditOwnComment (AD-R14): a click in one's own comment opens
// its editor at the word; an agent's comment opens nothing.
func TestClickToEditOwnComment(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, cid := editorFixture(t, "CTC", "Text.")
		agent, err := env.Deps.Core.EnsureAgent(context.Background(), env.Deps.Actor.ID, "builder")
		if err != nil {
			t.Fatal(err)
		}
		theirs, err := env.Deps.Core.AddComment(context.Background(), agent.ID, f.tickets[0].ID, "An agent wrote this.")
		if err != nil {
			t.Fatal(err)
		}
		p := openSized(t, env, w, sc)
		p.goTo("/t/CTC-1")
		eval[bool](p, `(window.vqStayed = true, true)`)
		p.click(`[role="tab"][data-tab="comments"]`)
		p.watchEdits()
		p.clickWord(`#c-`+theirs.ID, "agent")
		p.openedNothing("a click on an agent's comment")

		box := `#c-body-` + cid
		p.clickWord(`#c-`+cid+` [data-click-edit]`, "comment")
		p.mounted(box)
		p.until(p.boxFocused(box))
		at := strings.Index("My comment.", "comment")
		h := p.head(box)
		if h < at || h > at+len("comment") {
			t.Fatalf("the cursor is at %d, want in comment at %d", h, at)
		}
		p.key("Z")
		p.chord(modKey, "Enter", "Enter", 13)
		want := "My comment."[:h] + "Z" + "My comment."[h:]
		p.until(`!document.querySelector(` + js(box) + `) && document.querySelector("#c-` + cid + ` [data-click-edit]").textContent.indexOf(` + js(want) + `) >= 0`)
		if !eval[bool](p, `window.vqStayed === true`) {
			t.Error("the page reloaded")
		}
		p.endChecks(w)
	})
}

// TestClickOnLinkFollows (Review focus 5): a linked key, an image, a task
// box, a git name before and after it resolves, a drag that selects text
// and a Cmd+click each do what they did before, and no editor opens.
func TestClickOnLinkFollows(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("docs/a.md", "## Intro\n", "docs")
	img := galleryPNG(t, 80, 40)
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env := webtest.New(t)
		f := newProject(t, env, "CLK")
		ctx := context.Background()
		dir, main := r.Dir, "main"
		if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
			t.Fatal(err)
		}
		tk := f.ticket("Links", "")
		f.ticket("Other", "")
		up := env.Client().Upload("/t/CLK-1/attachments", "pic.png", "image/png", img)
		if up.Status != 201 {
			t.Fatalf("upload %d", up.Status)
		}
		var att struct{ Markdown string }
		if err := json.Unmarshal([]byte(up.Body), &att); err != nil {
			t.Fatal(err)
		}
		body := "See CLK-2 now.\n\n" + att.Markdown + "\n\n- [ ] a task\n\nPath docs/a.md and gone docs/missing.md here.\n\nPlain words to select here."
		if _, err := env.Deps.Core.PatchTicket(ctx, env.Deps.Actor.ID, tk.ID, core.TicketPatch{Body: &body}, 0); err != nil {
			t.Fatal(err)
		}
		p := openSized(t, env, w, sc)
		noStream(p)
		release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.URL.Path == "/p/CLK/git-links" })
		p.goTo("/t/CLK-1")
		p.watchEdits()
		const text = `#ticket-desc [data-click-edit]`

		// A git name still being asked about.
		p.until(`!!document.querySelector("#ticket-desc span[data-git][data-git-asked]")`)
		p.clickWord(`#ticket-desc span[data-git]`, "docs/a.md")
		p.openedNothing("a click on a git name being resolved")
		release()
		p.until(`[...document.querySelectorAll("#ticket-desc a[title]")].some(a => a.textContent === "docs/a.md") && !!document.querySelector("#ticket-desc span[data-git-done]")`)
		p.clickWord(`#ticket-desc span[data-git-done]`, "docs/missing.md")
		p.openedNothing("a click on a git name that resolved to nothing")

		// The image and the task box.
		p.until(`(function () { var i = document.querySelector("#ticket-desc img"); return !!i && i.complete && i.naturalWidth > 0; })()`)
		eval[bool](p, `(document.querySelector("#ticket-desc img").scrollIntoView({block: "center"}), true)`)
		ir := p.rect(`#ticket-desc img`)
		p.do(clickAt(ir.cx(), ir.Top+ir.Height/2))
		p.openedNothing("a click on an image")
		eval[bool](p, `(document.querySelector("#ticket-desc input[type=checkbox]").scrollIntoView({block: "center"}), true)`)
		p.framed()
		cr := p.rect(`#ticket-desc input[type=checkbox]`)
		p.do(clickAt(cr.cx(), cr.Top+cr.Height/2))
		p.openedNothing("a click on a task box")

		// A drag that selects text keeps the selection.
		last := text + ` p:last-of-type`
		a := p.wordRect(last, "Plain")
		b := p.wordRect(last, "select")
		y := a.Top + a.Height/2
		p.mouseAt(input.DispatchMouseEventTypeMouseMoved, a.Left+1, y, 0, 0)
		p.mouseAt(input.DispatchMouseEventTypeMousePressed, a.Left+1, y, 1, 0)
		p.mouseAt(input.DispatchMouseEventTypeMouseMoved, (a.Left+b.Right)/2, b.Top+b.Height/2, 1, 0)
		p.mouseAt(input.DispatchMouseEventTypeMouseMoved, b.Right-1, b.Top+b.Height/2, 1, 0)
		p.mouseAt(input.DispatchMouseEventTypeMouseReleased, b.Right-1, b.Top+b.Height/2, 0, 0)
		p.openedNothing("a drag that selects")
		if got := eval[string](p, `getSelection().toString()`); !strings.Contains(got, "Plain words") {
			t.Errorf("the selection is %q", got)
		}

		// Cmd+click on plain text.
		eval[bool](p, `(getSelection().removeAllRanges(), true)`)
		c := p.wordRect(last, "words")
		p.mouseAt(input.DispatchMouseEventTypeMousePressed, c.cx(), c.Top+c.Height/2, 1, int64(kb.ModifierMeta))
		p.mouseAt(input.DispatchMouseEventTypeMouseReleased, c.cx(), c.Top+c.Height/2, 0, int64(kb.ModifierMeta))
		p.openedNothing("a Cmd+click")
		p.endChecks(w)

		// The linked key goes to its ticket; the git link to its file.
		p.reloaded(func() { p.clickWord(`#ticket-desc a[href="/t/CLK-2"]`, "CLK-2") }, `location.pathname === "/t/CLK-2"`)
		p.goTo("/t/CLK-1")
		p.until(`[...document.querySelectorAll("#ticket-desc a[title]")].some(a => a.textContent === "docs/a.md")`)
		p.reloaded(func() { p.clickWord(`#ticket-desc a[href^="/p/CLK/files/"]`, "docs/a.md") }, `location.pathname === "/p/CLK/files/docs/a.md"`)
	})
}

// discardAsked is the condition that #vq-confirm asks to discard.
const discardAsked = `(function () { var d = document.getElementById("vq-confirm"); return d.open && d.querySelector("[data-confirm-message]").textContent === "Discard your changes?" && d.querySelector("[data-confirm-ok]").textContent === "Discard"; })()`

// TestEscapeAsks (AD-R11, AD-R14): Escape or Cancel with changes asks
// "Discard your changes?"; Cancel there keeps the editor and its text, and
// the focus goes back where it was; Discard closes it and posts nothing;
// without changes they close at once.
func TestEscapeAsks(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, cid := editorFixture(t, "ESC", "Text.")
		p := openSized(t, env, w, sc)
		p.goTo("/t/ESC-1")
		const desc = `#ticket-desc textarea`
		const shut = `!document.querySelector("#ticket-desc textarea") && !document.getElementById("vq-confirm").open`
		for _, via := range []string{"escape", "cancel"} {
			p.click(`[data-desc-edit]`)
			p.mounted(desc)
			p.typeInto(desc, " Typed.")
			ask := func() {
				if via == "escape" {
					p.key(escape)
				} else {
					p.click(`[data-desc-cancel]`)
				}
				p.until(discardAsked)
			}
			ask()
			p.click(`#vq-confirm [data-confirm-cancel]`)
			// The focus goes back where the question came from: the editor
			// for Escape, the Cancel link for a click on it.
			back := p.boxFocused(desc)
			if via == "cancel" {
				back = `document.activeElement.matches("[data-desc-cancel]")`
			}
			p.until(`!document.getElementById("vq-confirm").open && ` + back)
			if v := p.value(desc); v != "Text. Typed." {
				t.Fatalf("%s: Cancel left %q", via, v)
			}
			ask()
			p.click(`#vq-confirm [data-confirm-ok]`)
			p.until(shut)
			if n := p.srv.requests("POST /t/ESC-1/fields"); n != 0 {
				t.Fatalf("%s: Discard posted %d times", via, n)
			}
			if got := f.now(f.tickets[0].ID).Body; got != "Text." {
				t.Fatalf("%s: saved %q", via, got)
			}
			// Without changes: closed at once.
			p.click(`[data-desc-edit]`)
			p.mounted(desc)
			if via == "escape" {
				p.until(p.boxFocused(desc))
				p.key(escape)
			} else {
				p.click(`[data-desc-cancel]`)
			}
			p.until(shut)
		}

		// A comment being edited asks the same.
		p.click(`[role="tab"][data-tab="comments"]`)
		box := `#c-body-` + cid
		p.click(`#c-` + cid + ` [data-comment-edit]`)
		p.mounted(box)
		p.typeInto(box, "!")
		p.key(escape)
		p.until(discardAsked)
		p.click(`#vq-confirm [data-confirm-ok]`)
		p.until(`!document.querySelector(` + js(box) + `) && !document.getElementById("vq-confirm").open`)
		if n := p.srv.requests("POST /t/ESC-1/comments/" + cid); n != 0 {
			t.Fatalf("Discard posted the comment %d times", n)
		}
		p.endChecks(w)
	})
}

// TestEditorsSurviveRefreshes (Review focus 2, AD-R14): with the
// description, a comment edit and the plan open and typed in, a status
// change, a comment and a decision from elsewhere refresh the head, the
// attachments and the decisions, and leave each editor's text, cursor and
// focus alone. The description then saves (its stale save keeps the text,
// with the description as it is now folded under the note), and a reload
// shows the agent's comment and the saved text.
func TestEditorsSurviveRefreshes(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, cid := editorFixture(t, "SRV", "Text.")
		ctx := context.Background()
		tk := f.tickets[0]
		on := true // the decisions part is drawn with the workflow on
		if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: &on}); err != nil {
			t.Fatal(err)
		}
		p := openSized(t, env, w, sc)
		p.goTo("/t/SRV-1")
		const desc, plan = `#ticket-desc textarea`, `#plan textarea`
		box := `#c-body-` + cid
		p.click(`[data-desc-edit]`)
		p.mounted(desc)
		p.typeInto(desc, " Mine.")
		p.click(`[role="tab"][data-tab="plan"]`)
		p.click(`[data-plan-edit]`)
		p.mounted(plan)
		p.typeInto(plan, "Planned.")
		p.click(`[role="tab"][data-tab="comments"]`)
		p.click(`#c-` + cid + ` [data-comment-edit]`)
		p.mounted(box)
		p.typeInto(box, " Edited.")
		p.key(kb.ArrowLeft)
		state := `JSON.stringify([` + js(desc) + `, ` + js(plan) + `, ` + js(box) + `].map(function (s) {
			var t = document.querySelector(s);
			return [t.vqView === t.vqKept, t.value, t.vqView.state.selection.main.head];
		}))`
		eval[bool](p, `([`+js(desc)+`, `+js(plan)+`, `+js(box)+`].forEach(function (s) { var t = document.querySelector(s); t.vqKept = t.vqView; }), true)`)
		before := eval[string](p, state)

		agent, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "builder")
		if err != nil {
			t.Fatal(err)
		}
		done := f.status["Done"].ID
		if _, err := env.Deps.Core.PatchTicket(ctx, agent.ID, tk.ID, core.TicketPatch{StatusID: &done}, 0); err != nil {
			t.Fatal(err)
		}
		p.until(chip("status") + ` === "Done"`)
		if _, err := env.Deps.Core.AddComment(ctx, agent.ID, tk.ID, "Agent says hi."); err != nil {
			t.Fatal(err)
		}
		if _, err := env.Deps.Core.AskDecision(ctx, agent.ID, core.DecisionInput{ProjectID: f.project.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionQuestion,
			Question: "Red or blue?", Options: []core.Option{{Label: "Red"}, {Label: "Blue"}}}); err != nil {
			t.Fatal(err)
		}
		p.until(`document.getElementById("ticket-decisions").textContent.indexOf("Red or blue?") >= 0`)
		if up := env.Client().Upload("/t/SRV-1/attachments", "late.txt", "text/plain", []byte("late")); up.Status != 201 {
			t.Fatalf("upload %d", up.Status)
		}
		p.until(`document.getElementById("attachments").textContent.indexOf("late.txt") >= 0`)
		if after := eval[string](p, state); after != before {
			t.Fatalf("the editors changed: %s, was %s", after, before)
		}
		if !eval[bool](p, p.boxFocused(box)) {
			t.Error("the comment editor lost the focus")
		}

		// The description saves: stale at first, the text kept with the
		// description as it is now folded under the note; then for real.
		p.click(`[role="tab"][data-tab="description"]`)
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(`!!document.querySelector("#ticket-desc details[data-desc-current]")`)
		if v := p.value(desc); v != "Text. Mine." {
			t.Fatalf("the stale save left %q", v)
		}
		if got := eval[string](p, `document.querySelector("#ticket-desc details[data-desc-current]").textContent`); !strings.Contains(got, "Current description") || !strings.Contains(got, "Text.") {
			t.Errorf("the fold says %q", got)
		}
		p.click(`[data-desc-form] button[type="submit"]`)
		p.until(`!document.querySelector("#ticket-desc textarea")`)
		p.goTo("/t/SRV-1")
		p.until(`document.querySelector("#ticket-desc [data-click-edit]").textContent.indexOf("Text. Mine.") >= 0 && document.getElementById("ticket-talk").textContent.indexOf("Agent says hi.") >= 0`)
		p.endChecks(w)
	})
}

// TestClickToEditNoJS: without JavaScript nothing is a click target, and
// Edit and "Add a description" go to ?edit=description.
func TestClickToEditNoJS(t *testing.T) {
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, f, _ := editorFixture(t, "CNJ", "Some text.")
		f.ticket("Empty", "")
		p := openSized(t, env, w, sc)
		if _, err := chromedp.Call(p.ctx, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true}); err != nil {
			t.Fatal(err)
		}
		p.do(chromedp.Navigate(env.Server.URL + "/t/CNJ-1"))
		p.do(chromedp.WaitVisible(chromedp.CSS(`#ticket-desc [data-click-edit]`)))
		p.do(chromedp.Click(chromedp.CSS(`#ticket-desc [data-click-edit] p`), chromedp.NodeVisible))
		if eval[bool](p, `!!document.querySelector("#ticket-desc textarea") || location.search !== ""`) {
			t.Fatal("a click on the text did something without JavaScript")
		}
		p.do(chromedp.Click(chromedp.CSS(`#ticket-desc [data-edit-control]`), chromedp.NodeVisible))
		p.do(chromedp.WaitVisible(chromedp.CSS(`#ticket-desc textarea`)))
		if got := p.path(); got != "/t/CNJ-1?edit=description" {
			t.Errorf("Edit went to %q", got)
		}
		p.do(chromedp.Navigate(env.Server.URL + "/t/CNJ-2"))
		p.do(chromedp.WaitVisible(chromedp.CSS(`#ticket-desc [data-edit-control]`)))
		if got := eval[string](p, `document.querySelector("#ticket-desc [data-edit-control]").textContent.trim()`); got != "Add a description" {
			t.Errorf("the empty description says %q", got)
		}
		p.do(chromedp.Click(chromedp.CSS(`#ticket-desc [data-edit-control]`), chromedp.NodeVisible))
		p.do(chromedp.WaitVisible(chromedp.CSS(`#ticket-desc textarea`)))
		if got := p.path(); got != "/t/CNJ-2?edit=description" {
			t.Errorf("Add a description went to %q", got)
		}
		p.endChecks(w)
	})
}
