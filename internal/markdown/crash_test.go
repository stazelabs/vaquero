package markdown

import (
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// crashInput panicked goldmark v1.8.2 (index out of range): a blockquote
// marker, a tab, then a backtick (VAQ-333).
const crashInput = "> \t`"

func TestCrashInputRenders(t *testing.T) {
	for name, got := range map[string]string{
		"Render":    string(Render(crashInput)),
		"RenderDoc": string(RenderDoc(crashInput)),
		"Parse":     string(Parse(crashInput).HTML(Links{})),
	} {
		if !strings.Contains(got, "<blockquote>") || !strings.Contains(got, "`") {
			t.Errorf("%s(%q) = %q, want a blockquote holding the backtick", name, crashInput, got)
		}
	}
}

// panicky is an inline parser that panics on "!", standing in for a parser
// bug on some input.
type panicky struct{}

func (panicky) Trigger() []byte { return []byte{'!'} }
func (panicky) Parse(ast.Node, text.Reader, parser.Context) ast.Node {
	panic("parser bug")
}

func withPanickyParser(t *testing.T) {
	t.Helper()
	oldMD, oldDoc := md, docMD
	t.Cleanup(func() { md, docMD = oldMD, oldDoc })
	opt := goldmark.WithParserOptions(parser.WithInlineParsers(util.Prioritized(panicky{}, 0)))
	md, docMD = goldmark.New(opt), goldmark.New(opt)
}

func TestParserPanicShowsTextAsWritten(t *testing.T) {
	withPanickyParser(t)
	src := "## Heading\n\n<b>a</b> & !x"
	want := "<pre>## Heading\n\n&lt;b&gt;a&lt;/b&gt; &amp; !x</pre>"
	if got := string(Render(src)); got != want {
		t.Errorf("Render = %q, want %q", got, want)
	}
	html, heads, ok := RenderDocHeadings(src)
	if string(html) != want || heads != nil || ok {
		t.Errorf("RenderDocHeadings = %q, %v, %v; want %q, no headings, not ok", html, heads, ok, want)
	}
	d := Parse(src)
	if got := string(d.HTML(Links{})); got != want {
		t.Errorf("Parse.HTML = %q, want %q", got, want)
	}
	if f := d.Found(); len(f.Tickets)+len(f.Projects)+len(f.Decisions) != 0 {
		t.Errorf("Found = %+v, want nothing", f)
	}
}
