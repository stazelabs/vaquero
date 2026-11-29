package markdown_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/markdown"
)

const ulid = "01JD8X4Z3K5M6N7P8Q9R0S1T2V"

// pageLinks is a page that knows VAQ, VAQ-12, VAQ-3 and one decision, and
// takes git names.
func pageLinks() markdown.Links {
	return markdown.Links{
		Tickets: map[string]markdown.Target{
			"VAQ-12": {Href: "/t/VAQ-12", Title: "VAQ-12 · Twelve"},
			"VAQ-3":  {Href: "/t/VAQ-3", Title: "VAQ-3 · Three"},
		},
		Projects:  map[string]markdown.Target{"VAQ": {Href: "/p/VAQ", Title: "Vaquero"}},
		Decisions: map[string]markdown.Target{ulid: {Href: "/decisions/" + ulid, Title: "Decision"}},
		Git:       true,
	}
}

// pieces writes LinkText's answer compactly: [text](href), {kind:ref|text}.
func pieces(ps []markdown.Piece) string {
	var b strings.Builder
	for _, p := range ps {
		switch {
		case p.Href != "":
			b.WriteString("[" + p.Text + "](" + p.Href + ")")
		case p.Git != "":
			b.WriteString("{" + p.Git + ":" + p.Ref + "|" + p.Text + "}")
		default:
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// AA-R2: each kind and its near misses.
func TestNameGrammar(t *testing.T) {
	l := pageLinks()
	for _, c := range []struct{ in, want string }{
		{"VAQ-12", "[VAQ-12](/t/VAQ-12)"},
		{"VAQ-012", "[VAQ-012](/t/VAQ-12)"},
		{"vaq-12", "{branch:vaq-12|vaq-12}"}, // lower case is a branch, never a key
		{"VAQ-12.", "[VAQ-12](/t/VAQ-12)."},
		{"(VAQ-12)", "([VAQ-12](/t/VAQ-12))"},
		{"VAQ-12a", "VAQ-12a"},
		{"VAQ-12's", "[VAQ-12](/t/VAQ-12)'s"},
		{"VAQ-0", "VAQ-0"},
		{"VAQ-13", "VAQ-13"}, // no ticket
		{ulid, "[" + ulid + "](/decisions/" + ulid + ")"},
		{"decision " + ulid + ".", "decision [" + ulid + "](/decisions/" + ulid + ")."},
		{"ABCDEFGHJKMNPQRSTVWXYZ0123", "ABCDEFGHJKMNPQRSTVWXYZ0123"}, // 26 characters, not a ULID
		{"81JD8X4Z3K5M6N7P8Q9R0S1T2V", "81JD8X4Z3K5M6N7P8Q9R0S1T2V"}, // first character past 7
		{"v0.1.10", "{tag:v0.1.10|v0.1.10}"},
		{"v1.2.0-rc.1", "{tag:v1.2.0-rc.1|v1.2.0-rc.1}"},
		{"v0.1.10.", "{tag:v0.1.10|v0.1.10}."},
		{"v1", "v1"},
		{"8df9fa1", "{commit:8df9fa1|8df9fa1}"},
		{"826b1f7e0c3d4a5b6c7d8e9f0a1b2c3d4e5f6a7b", "{commit:826b1f7e0c3d4a5b6c7d8e9f0a1b2c3d4e5f6a7b|826b1f7e0c3d4a5b6c7d8e9f0a1b2c3d4e5f6a7b}"},
		{"deadbeef", "deadbeef"},
		{"20261127", "20261127"},
		{"8df9fa", "8df9fa"}, // six
		{"run-v", "{branch:run-v|run-v}"},
		{"run-aa", "{branch:run-aa|run-aa}"},
		{"vaq-12-slug", "{branch:vaq-12-slug|vaq-12-slug}"},
		{"oth-12-slug", "oth-12-slug"}, // no project OTH
		{"side-by-side", "side-by-side"},
		{"docs/a.md#intro", "{path:docs/a.md#intro|docs/a.md#intro}"},
		{"docs/a.md#Intro", "docs/a.md#Intro"}, // not an anchor references take
		{"./docs/a.md", "{path:docs/a.md|./docs/a.md}"},
		{"router.go:42", "{path:router.go|router.go}:42"},
		{"router.go:42-50.", "{path:router.go|router.go}:42-50."},
		{"README.md", "{path:README.md|README.md}"},
		{"go.mod,", "{path:go.mod|go.mod},"},
		{"a//b", "a//b"},
		{"../x", "../x"},
		{".git/config", ".git/config"},
		{"e.g.", "e.g."},
		{"i.e.", "i.e."},
		{"1.5", "1.5"},
		{"a&b/c", "a&b/c"},
		{"VAQ", "[VAQ](/p/VAQ)"},
		{"VAQUERO", "VAQUERO"},
		{"OK", "OK"},
		{"See VAQ-12, VAQ-3; and docs/a.md.", "See [VAQ-12](/t/VAQ-12), [VAQ-3](/t/VAQ-3); and {path:docs/a.md|docs/a.md}."},
	} {
		if got := pieces(markdown.LinkText(c.in, l)); got != c.want {
			t.Errorf("%q: got %s, want %s", c.in, got, c.want)
		}
	}
}

func TestFindText(t *testing.T) {
	got := markdown.FindText("VAQ-012 and VAQ-12, OTH-3 then API " + ulid + " vaq-4-x VAQ-3 " + ulid)
	want := markdown.Found{
		Tickets:   []string{"VAQ-12", "OTH-3", "VAQ-3"},
		Projects:  []string{"API", "VAQ"},
		Decisions: []string{ulid},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got := markdown.FindText("nothing here"); len(got.Tickets)+len(got.Projects)+len(got.Decisions) != 0 {
		t.Fatalf("found %+v", got)
	}
}

// Doc.Found lists what the text names outside code and links.
func TestDocFound(t *testing.T) {
	src := "VAQ-12 and VAQ-012 `OTH-1` [OTH-2](/x)\n\n```\nOTH-3\n```\n\n- OTH-4 in **bold VAQ-3**\n"
	got := markdown.Parse(src).Found()
	want := markdown.Found{Tickets: []string{"VAQ-12", "OTH-4", "VAQ-3"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// AA-R3: nothing links in a code block; a code span links only when it is
// one git name, around its <code>.
func TestLinksSkipCode(t *testing.T) {
	src := "```\nVAQ-12 docs/a.md 8df9fa1\n```\n\n    VAQ-12 8df9fa1 docs/a.md\n\n" +
		"`VAQ-12` `VAQ` `" + ulid + "` `docs/a.md` `8df9fa1` `main` `see docs/a.md here`\n"
	got := string(markdown.Parse(src).HTML(pageLinks()))
	if strings.Contains(got, "<a ") {
		t.Errorf("a link in code:\n%s", got)
	}
	for _, want := range []string{
		"<pre><code>VAQ-12 docs/a.md 8df9fa1\n</code></pre>",
		"<pre><code>VAQ-12 8df9fa1 docs/a.md\n</code></pre>",
		"<code>VAQ-12</code> <code>VAQ</code> <code>" + ulid + "</code> ",
		`<span data-git="path" data-git-ref="docs/a.md"><code>docs/a.md</code></span>`,
		`<span data-git="commit" data-git-ref="8df9fa1"><code>8df9fa1</code></span>`,
		`<span data-git="branch" data-git-ref="main"><code>main</code></span>`,
		"<code>see docs/a.md here</code>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "data-git="); n != 3 {
		t.Errorf("%d git spans:\n%s", n, got)
	}
	l := pageLinks()
	l.Git = false
	if got := markdown.Parse(src).HTML(l); got != markdown.Render(src) {
		t.Errorf("without git:\n%s", got)
	}
}

// Nothing links inside a link, an autolink, an image or raw HTML.
func TestLinksSkipLinks(t *testing.T) {
	for _, src := range []string{
		"[VAQ-12](/x)",
		"[see `docs/a.md` VAQ-12](/x)",
		"https://example.com/VAQ-12",
		"https://example.com/commit/8df9fa1",
		"www.example.com/VAQ-12",
		"<https://example.com/VAQ-12>",
		"![VAQ-12 docs/a.md](https://example.com/x.png)",
		"![VAQ-12](/attachments/01h/x.png)",
		`<span title="VAQ-12 docs/a.md">`,
		"<div>\nVAQ-12 docs/a.md\n</div>",
		"[x](/y \"VAQ-12 docs/a.md\")",
	} {
		got := string(markdown.Parse(src).HTML(pageLinks()))
		if strings.Contains(got, `href="/t/VAQ-12"`) || strings.Contains(got, "data-git") {
			t.Errorf("%q linked inside:\n%s", src, got)
		}
		if strings.Count(got, "<a ") > 1 {
			t.Errorf("%q nested:\n%s", src, got)
		}
	}
}

// A name with no target, or a git name without Links.Git, is the text it
// was: the HTML is Render's.
func TestLinksResolveOnly(t *testing.T) {
	src := "VAQ-13 OTH-1 VAQ docs/a.md 8df9fa1 v0.1.10 run-v vaq-12-x " + ulid + "\n\n`docs/a.md`"
	l := markdown.Links{Tickets: map[string]markdown.Target{"VAQ-12": {Href: "/t/VAQ-12"}}}
	if got, want := markdown.Parse(src).HTML(l), markdown.Render(src); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// A target that isn't a page of the app links nothing.
	l = markdown.Links{Tickets: map[string]markdown.Target{"VAQ-13": {Href: "https://evil.example/"}, "OTH-1": {Href: "//evil.example/"}}}
	if got, want := markdown.Parse(src).HTML(l), markdown.Render(src); got != want {
		t.Fatalf("off-site target linked:\n%s", got)
	}
}

// corpus is markdown the renderer must keep as it was.
var corpus = []string{
	"",
	"   ",
	"plain words",
	"VAQ-12 is done; see VAQ-3.\nNext line VAQ-4\\\nhard break VAQ-5  \nspaces",
	"**VAQ-12** _VAQ-3_ ~~VAQ-4~~ `VAQ-5`",
	"- [ ] VAQ-12 task\n- [x] docs/a.md\n",
	"| a | VAQ-12 |\n|---|---|\n| docs/a.md | 8df9fa1 |\n",
	"# VAQ-12 heading\n\nSetext VAQ-3\n---\n",
	"> quoted VAQ-12\n> > deeper docs/a.md\n",
	"1. VAQ-12\n2. v0.1.10\n\n   VAQ-3 in a paragraph",
	"escaped \\(VAQ-12\\) and \\*VAQ-3\\* and VAQ-4\\.",
	"entities &amp;VAQ-12 &lt;VAQ-3&gt; &#40;VAQ-4&#41; &copy;",
	"VAQ-12\u0000null",
	"tabs\tVAQ-12\tdocs/a.md",
	"[ref]: /x\n\n[VAQ-12][ref] and [ref]",
	"VAQ-12<b>bold</b>VAQ-3",
	"a<span>VAQ-12</span>b",
	"_VAQ-12_x and VAQ-12_x and VAQ-12*x*",
	"foo@example.com VAQ-12@x",
	"run-v,run-aa;vaq-12-slug:3",
	"![alt](/attachments/01h/x.png) after VAQ-12",
	"`` `docs/a.md` `` and ` 8df9fa1 ` and `a\nb`",
	"line one VAQ-12\nline two\n\n\n\nVAQ-3",
	"“VAQ-12” ‘docs/a.md’ «VAQ»",
}

// articleExamples is the markdown article's text, whole and in blocks.
func articleExamples(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../help/articles/markdown.md")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	out := []string{src}
	for block := range strings.SplitSeq(src, "\n\n") {
		out = append(out, block, dedent(block))
	}
	return out
}

// dedent drops a four-space indent, so an indented example renders as the
// markdown it shows.
func dedent(s string) string {
	var lines []string
	for line := range strings.SplitSeq(s, "\n") {
		lines = append(lines, strings.TrimPrefix(line, "    "))
	}
	return strings.Join(lines, "\n")
}

// AA-R1: Render is Parse then HTML with no links.
func TestRenderUnchanged(t *testing.T) {
	for _, src := range append(articleExamples(t), corpus...) {
		if got, want := markdown.Parse(src).HTML(markdown.Links{}), markdown.Render(src); got != want {
			t.Errorf("%q:\nHTML   %s\nRender %s", src, got, want)
		}
	}
	if got := markdown.Parse("  \n ").HTML(pageLinks()); got != "" {
		t.Errorf("blank: %q", got)
	}
}

func TestLinksEscape(t *testing.T) {
	l := markdown.Links{Tickets: map[string]markdown.Target{
		"VAQ-1": {Href: "/t/VAQ-1", Title: `"><script>alert(1)</script>`},
		"VAQ-2": {Href: `/t/VAQ-2"onmouseover="alert(1)`, Title: "x"},
	}, Git: true}
	got := string(markdown.Parse("VAQ-1 VAQ-2 `a\"b/c` a\"b/c `a'b` `a<b>/c` `a&amp;b/c`").HTML(l))
	for _, bad := range []string{"<script", `"onmouseover`, `data-git-ref="a`, "<b>"} {
		if strings.Contains(got, bad) {
			t.Errorf("rendered %q:\n%s", bad, got)
		}
	}
	if !strings.Contains(got, `<a href="/t/VAQ-1" title="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;" rel="nofollow">VAQ-1</a>`) {
		t.Errorf("title not kept escaped:\n%s", got)
	}
	if handlerAttr.MatchString(got) {
		t.Errorf("handler:\n%s", got)
	}
}

func TestLinkText(t *testing.T) {
	got := markdown.LinkText("added a reference to docs/a.md on VAQ-3", pageLinks())
	want := []markdown.Piece{
		{Text: "added a reference to "},
		{Text: "docs/a.md", Git: "path", Ref: "docs/a.md"},
		{Text: " on "},
		{Text: "VAQ-3", Href: "/t/VAQ-3", Title: "VAQ-3 · Three"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	l := pageLinks()
	l.Git = false
	if got := markdown.LinkText("docs/a.md and VAQ-99", l); !reflect.DeepEqual(got, []markdown.Piece{{Text: "docs/a.md and VAQ-99"}}) {
		t.Fatalf("unresolved: %+v", got)
	}
	if got := markdown.LinkText("", l); len(got) != 0 {
		t.Fatalf("empty: %+v", got)
	}
}

// A target holding a control character, or one a browser would read as
// another site, is no link in Render's HTML or in LinkText's pieces.
func TestControlHrefIsNoLink(t *testing.T) {
	for _, href := range []string{"/\t/evil", "/\n/evil", "/\r/evil", "/\x7f", "/\u0085", "//evil", `/\evil`, "/t/VAQ-1\x00", "/ok\u009f"} {
		l := markdown.Links{Tickets: map[string]markdown.Target{"VAQ-1": {Href: href, Title: "x"}}}
		if got, want := markdown.Parse("see VAQ-1").HTML(l), markdown.Render("see VAQ-1"); got != want {
			t.Errorf("%q linked: %s", href, got)
		}
		if got := markdown.LinkText("see VAQ-1", l); !reflect.DeepEqual(got, []markdown.Piece{{Text: "see VAQ-1"}}) {
			t.Errorf("%q gave pieces %+v", href, got)
		}
	}
}
