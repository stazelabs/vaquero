package markdown

import (
	"bytes"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

// pristine is md as it was before the linker: no transformer, no ref
// renderer. Render must still match it where the text names nothing.
var pristine = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(rawAsText{}, 100), util.Prioritized(images{}, 100))),
)

func renderPristine(src string) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	var b bytes.Buffer
	if err := pristine.Convert([]byte(src), &b); err != nil {
		return html.EscapeString(src)
	}
	return policy.Sanitize(b.String())
}

var (
	htmlTagRe    = regexp.MustCompile(`<[^>]*>`)
	htmlAnchorRe = regexp.MustCompile(`<(/?)a[\s>]`)
)

// visible is the text a reader sees in rendered HTML.
func visible(s string) string { return html.UnescapeString(htmlTagRe.ReplaceAllString(s, "")) }

// nestedAnchor reports whether an <a> opens inside another.
func nestedAnchor(s string) bool {
	depth := 0
	for _, m := range htmlAnchorRe.FindAllStringSubmatch(s, -1) {
		if m[1] == "/" {
			depth--
			continue
		}
		if depth++; depth > 1 {
			return true
		}
	}
	return false
}

// fuzzTitles are hostile titles a target may carry.
var fuzzTitles = []string{"", `"><script>alert(1)</script>`, "VAQ-1 · a \"quoted\" <b>title</b> & more", "\x00\x1f\u0085"}

// badHrefs are targets that would leave the app; every one holds "evil", so a
// link to one is easy to spot.
var badHrefs = []string{"/\t/evil", "/\n/evil", "/\r/evil", "/\x7fevil", "/\u0085evil", "//evil", `/\evil`, "https://evil", "evil"}

// fuzzLinks resolves every name src names, some with hostile targets.
func fuzzLinks(src string, mask uint8, git bool) Links {
	f := Parse(src).Found()
	l := Links{Tickets: map[string]Target{}, Projects: map[string]Target{}, Decisions: map[string]Target{}, Git: git}
	i := 0
	add := func(m map[string]Target, key, base string) {
		i++
		if mask&(1<<(i%8)) != 0 {
			return
		}
		href := base + key
		if mask&0x80 != 0 {
			href = badHrefs[i%len(badHrefs)]
		}
		m[key] = Target{Href: href, Title: fuzzTitles[i%len(fuzzTitles)]}
	}
	for _, k := range f.Tickets {
		add(l.Tickets, k, "/t/")
	}
	for _, k := range f.Projects {
		add(l.Projects, k, "/p/")
	}
	for _, k := range f.Decisions {
		add(l.Decisions, k, "/decisions/")
	}
	return l
}

func FuzzLinks(f *testing.F) {
	for _, s := range []string{
		"VAQ-12 docs/a.md 8df9fa1 v0.1.10 run-v vaq-12-slug VAQ 01JD8X4Z3K5M6N7P8Q9R0S1T2V",
		"`docs/a.md` `main` `VAQ-1`\n\n```\nVAQ-1\n```",
		"[VAQ-1](/x) https://x/VAQ-1 ![VAQ-1](/y) <b>VAQ-1</b>",
		"escaped \\(VAQ-12\\) &amp;VAQ-3 &#40;VAQ-4&#41;\nVAQ-5\\\nVAQ-6  \nend",
		"| VAQ-1 | `x/y` |\n|---|---|\n| a | b |",
		"_VAQ-12_x VAQ-12_x **VAQ-1**-2 VAQ-1\u0000",
		"router.go:42. ./docs/a.md#intro, (VAQ-1)",
		"> \t`", // panicked goldmark v1.8.2 (VAQ-333)
	} {
		f.Add(s, uint8(0), true)
		f.Add(s, uint8(0x55), false)
		f.Add(s, uint8(0x80), true)
	}
	f.Fuzz(func(t *testing.T, src string, mask uint8, git bool) {
		plain := string(Render(src))
		if want := renderPristine(src); plain != want {
			t.Fatalf("Render changed:\n%q\n%q", plain, want)
		}
		l := fuzzLinks(src, mask, git)
		got := string(Parse(src).HTML(l))
		if visible(got) != visible(plain) {
			t.Fatalf("visible text changed:\n%q\n%q", got, plain)
		}
		if again := policy.Sanitize(got); again != got {
			t.Fatalf("not stable under the policy:\n%q\n%q", got, again)
		}
		if strings.Contains(got, "evil") && !strings.Contains(src, "evil") {
			t.Fatalf("a bad target reached the page:\n%q", got)
		}
		if nestedAnchor(got) {
			t.Fatalf("nested links:\n%q", got)
		}
		for _, p := range LinkText(src, l) {
			if p.Href != "" && !safeHref(p.Href) {
				t.Fatalf("piece %+v", p)
			}
		}
		var b strings.Builder
		for _, p := range LinkText(src, l) {
			b.WriteString(p.Text)
		}
		if b.String() != src {
			t.Fatalf("LinkText changed the text: %q", b.String())
		}
	})
}

// AA-R4: the policy keeps the git span's two attributes only in their
// grammar, and only on span.
func TestPolicyGitSpans(t *testing.T) {
	for in, want := range map[string]string{
		`<span data-git="path" data-git-ref="docs/a.md">x</span>`:   `<span data-git="path" data-git-ref="docs/a.md">x</span>`,
		`<span data-git="evil" data-git-ref="docs/a.md">x</span>`:   `<span data-git-ref="docs/a.md">x</span>`,
		`<span data-git="tag" data-git-ref="a&#34;b">x</span>`:      `<span data-git="tag">x</span>`,
		`<span data-git="tag" data-git-ref="a&lt;b">x</span>`:       `<span data-git="tag">x</span>`,
		`<span data-git="tag" data-git-ref="a\b">x</span>`:          `<span data-git="tag">x</span>`,
		"<span data-git=\"tag\" data-git-ref=\"a\u0085b\">x</span>": `<span data-git="tag">x</span>`,
		`<b data-git="path" data-git-ref="x">x</b>`:                 `<b>x</b>`,
		`<a href="/t/VAQ-1" title="VAQ-1 · a?">x</a>`:               `<a href="/t/VAQ-1" title="VAQ-1 · a?" rel="nofollow">x</a>`,
	} {
		if got := policy.Sanitize(in); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", in, got, want)
		}
	}
	long := `<span data-git="path" data-git-ref="` + strings.Repeat("a", 4201) + `">x</span>`
	if got := policy.Sanitize(long); strings.Contains(got, "data-git-ref") {
		t.Errorf("long ref kept")
	}
}

// safeHref is the fuzz's own reading of a page of the app: one leading /,
// not // or /\, and no C0, DEL or C1 control anywhere.
func safeHref(h string) bool {
	if !strings.HasPrefix(h, "/") || strings.HasPrefix(h, "//") || strings.HasPrefix(h, `/\`) {
		return false
	}
	return !strings.ContainsFunc(h, func(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) })
}
