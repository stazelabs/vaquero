// Package markdown renders the markdown people and agents write in ticket
// bodies and comments.
//
// goldmark renders it, showing raw HTML as escaped text (so "use <Select>"
// keeps its word instead of losing it), then bluemonday's policy for
// user-written content strips anything that could run: script, event
// handlers, and javascript:, vbscript: or data: links (goldmark alone lets
// a <javascript:...> autolink through). Every link gets rel="nofollow".
//
// Images: only the app's own attachments (a destination starting with
// /attachments/) render as <img>. Any other image becomes a link to its URL
// labelled with its alt text, since the page CSP loads images only from
// 'self' and a remote image would show broken.
//
// RenderDoc is the same for a repository document shown in the file view,
// plus an id on every heading: "doc-" and the heading's text in lower-case
// letters, digits and hyphens (docIDs), so a reference's anchor lands and
// no id can collide with the page's own. Raw HTML is text and goldmark's
// attribute syntax is off, so docIDs is the only source of ids; the doc
// policy also allows an id only on h1 to h6 and only in that form.
//
// Parse, Found and HTML (links.go, VAQ-226) are Render with names linked:
// ticket keys, project keys and decision ids the page resolved, and git
// names as spans app.js looks up. Render is Parse then HTML with no links.
// RenderDoc takes no links.
//
// The linker: Parse finds names as text is rendered (Doc.Found; FindText for
// plain text), Doc.HTML(Links) links only what the caller resolved, and
// LinkText splits plain text into Pieces. No database read or git runs here;
// resolvers are passed in. Never inside a code block, and inside a code span
// only when the span is exactly one git name (AA-R3). An Href with a control
// character, or starting // or /\, is no link (TestControlHrefIsNoLink,
// FuzzLinks).
package markdown

import (
	"bufio"
	"bytes"
	stdhtml "html"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var (
	// md finds names as it parses (linker, links.go); a name renders as
	// the text it was unless Doc.HTML is given its target.
	md = goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(linker{}, 100))),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(rawAsText{}, 100), util.Prioritized(images{}, 100), util.Prioritized(refs{}, 100))),
	)
	// titleRe is a link's title: any text but control characters.
	titleRe = regexp.MustCompile("^[^\x00-\x1f\x7f-\u009f]{0,500}$")
	policy  = func() *bluemonday.Policy {
		p := bluemonday.UGCPolicy()
		p.RequireNoFollowOnLinks(true)
		// Task-list checkboxes render read-only.
		p.AllowAttrs("type").Matching(bluemonday.SpaceSeparatedTokens).OnElements("input")
		p.AllowAttrs("checked", "disabled").OnElements("input")
		// A linked name's title ("VAQ-12 · Its title"), which the UGC
		// policy's global title pattern drops for its middle dot.
		p.AllowAttrs("title").Matching(titleRe).OnElements("a")
		// A git name for app.js to look up after the page loads (AA-R4).
		p.AllowAttrs("data-git").Matching(gitKinds).OnElements("span")
		p.AllowAttrs("data-git-ref").Matching(gitRefRe).OnElements("span")
		return p
	}()
)

var (
	docMD = goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(rawAsText{}, 100), util.Prioritized(images{}, 100))),
	)
	docID     = regexp.MustCompile(`^doc-[a-z0-9-]+$`)
	docPolicy = func() *bluemonday.Policy {
		p := bluemonday.UGCPolicy()
		p.RequireNoFollowOnLinks(true)
		p.AllowAttrs("type").Matching(bluemonday.SpaceSeparatedTokens).OnElements("input")
		p.AllowAttrs("checked", "disabled").OnElements("input")
		p.AllowAttrs("id").Matching(docID).OnElements("h1", "h2", "h3", "h4", "h5", "h6")
		return p
	}()
)

// asWritten is src shown as written: escaped, in one preformatted block.
// It is what a page shows when the parser fails on a text (VAQ-333), so a
// page always renders.
func asWritten(src string) template.HTML {
	return template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>") //nolint:gosec // escaped
}

// Render turns src into safe HTML. Blank input renders as "".
func Render(src string) (out template.HTML) {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	defer func() {
		if recover() != nil {
			out = asWritten(src)
		}
	}()
	var b bytes.Buffer
	if err := md.Convert([]byte(src), &b); err != nil {
		return template.HTML(template.HTMLEscapeString(src))
	}
	return template.HTML(policy.SanitizeBytes(b.Bytes())) //nolint:gosec // sanitized above
}

// DocOption changes how RenderDoc renders a document.
type DocOption func(*docOptions)

type docOptions struct{ at string }

// AtRevision keeps a document read at revision rev there (S-R2, VAQ-188):
// every relative link or image (no scheme or host, not starting with / or
// #, and naming no at= of its own) gets at=rev in its query, before its
// fragment. "" leaves links as written,
// as at main.
func AtRevision(rev string) DocOption { return func(o *docOptions) { o.at = rev } }

// RenderDoc turns a repository document into safe HTML with heading ids
// (doc-acceptance-criteria). Blank input renders as "".
func RenderDoc(src string, opts ...DocOption) template.HTML {
	h, _, _ := RenderDocHeadings(src, opts...)
	return h
}

// Heading is a document heading: its level, its text and the anchor a
// reference names for it (the id without the doc- prefix).
type Heading struct {
	Level        int
	Text, Anchor string
}

// RenderDocHeadings is RenderDoc and the document's headings in order. ok
// is false when the parser failed on src: it is shown as written, with no
// headings, and a page shows nothing that hangs on them (VAQ-336).
func RenderDocHeadings(src string, opts ...DocOption) (out template.HTML, heads []Heading, ok bool) {
	if strings.TrimSpace(src) == "" {
		return "", nil, true
	}
	defer func() {
		if recover() != nil {
			out, heads, ok = asWritten(src), nil, false
		}
	}()
	var o docOptions
	for _, f := range opts {
		f(&o)
	}
	var b bytes.Buffer
	ctx := parser.NewContext(parser.WithIDs(&docIDs{seen: map[string]bool{}}))
	source := []byte(src)
	doc := docMD.Parser().Parse(text.NewReader(source), parser.WithContext(ctx))
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering {
			id, _ := h.AttributeString("id")
			b, _ := id.([]byte)
			heads = append(heads, Heading{Level: h.Level, Text: headingText(h, source), Anchor: strings.TrimPrefix(string(b), "doc-")})
		}
		return ast.WalkContinue, nil
	})
	if o.at != "" {
		_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch l := n.(type) {
			case *ast.Link:
				l.Destination = atRevision(l.Destination, o.at)
			case *ast.Image: // shown as a link to the file unless an attachment
				l.Destination = atRevision(l.Destination, o.at)
			}
			return ast.WalkContinue, nil
		})
	}
	if err := docMD.Renderer().Render(&b, source, doc); err != nil {
		return asWritten(src), nil, false
	}
	return template.HTML(docPolicy.SanitizeBytes(b.Bytes())), heads, true //nolint:gosec // sanitized above
}

// headingText is a heading's plain text, markup dropped.
// headingText is a heading's text as the page shows it (VAQ-336):
// backslash escapes and entity references resolved, except inside code,
// and raw HTML as written (rawAsText shows it as text).
func headingText(h *ast.Heading, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(h, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Text:
			v := n.Segment.Value(src)
			if _, code := n.Parent().(*ast.CodeSpan); !code {
				v = asRendered(v)
			}
			b.Write(v)
			if n.SoftLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(n.Value)
		case *ast.RawHTML:
			for i := range n.Segments.Len() {
				seg := n.Segments.At(i)
				b.Write(seg.Value(src))
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

// asRendered is a text segment as goldmark's renderer writes it, as plain
// text: backslash escapes and entity references resolved in one pass, so
// an escaped "\&amp;" stays "&amp;" (html.DefaultWriter escapes what it
// writes; html.UnescapeString undoes only that).
func asRendered(seg []byte) []byte {
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	html.DefaultWriter.Write(w, seg)
	_ = w.Flush()
	return []byte(stdhtml.UnescapeString(buf.String()))
}

// atRevision is dest with at=rev added to its query when dest is a
// relative link; anything else comes back as it was.
func atRevision(dest []byte, rev string) []byte {
	d := string(dest)
	if d == "" || strings.HasPrefix(d, "/") || strings.HasPrefix(d, "#") {
		return dest
	}
	u, err := url.Parse(d)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.Query().Has("at") {
		return dest
	}
	base, frag, hasFrag := strings.Cut(d, "#")
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	out := base + sep + "at=" + url.QueryEscape(rev)
	if hasFrag {
		out += "#" + frag
	}
	return []byte(out)
}

// docIDs makes heading ids for RenderDoc: "doc-" and the text's lower-case
// ASCII letters and digits, every other run of characters one hyphen, the
// second of a name "-1" and so on.
type docIDs struct{ seen map[string]bool }

func (g *docIDs) Generate(value []byte, _ ast.NodeKind) []byte {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(string(value)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if hyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			hyphen = false
			b.WriteRune(r)
			continue
		}
		hyphen = true
	}
	base := "doc-" + b.String()
	if b.Len() == 0 {
		base = "doc-heading"
	}
	id := base
	for i := 1; g.seen[id]; i++ {
		id = base + "-" + strconv.Itoa(i)
	}
	g.seen[id] = true
	return []byte(id)
}

func (g *docIDs) Put(value []byte) { g.seen[string(value)] = true }

// rawAsText renders raw HTML, inline or as a block, as visible escaped text.
type rawAsText struct{}

func (rawAsText) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindRawHTML, renderRawInline)
	reg.Register(ast.KindHTMLBlock, renderRawBlock)
}

func renderRawInline(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		segs := n.(*ast.RawHTML).Segments
		for i := range segs.Len() {
			seg := segs.At(i)
			_, _ = w.Write(util.EscapeHTML(seg.Value(source)))
		}
	}
	return ast.WalkSkipChildren, nil
}

func renderRawBlock(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	b := n.(*ast.HTMLBlock)
	_, _ = w.WriteString("<p>")
	lines := b.Lines()
	for i := range lines.Len() {
		line := lines.At(i)
		_, _ = w.Write(util.EscapeHTML(line.Value(source)))
	}
	if b.HasClosure() {
		_, _ = w.Write(util.EscapeHTML(b.ClosureLine.Value(source)))
	}
	_, _ = w.WriteString("</p>\n")
	return ast.WalkContinue, nil
}

// attachmentPrefix starts the only image destinations shown as images.
const attachmentPrefix = "/attachments/"

// isAttachment reports whether dest is an attachment path: it starts with
// /attachments/ and has no ".." segment, even percent-encoded or split by
// a backslash (browsers read both as path separators), so it can't climb
// to another page of the app.
func isAttachment(dest string) bool {
	if !strings.HasPrefix(dest, attachmentPrefix) || strings.Contains(dest, `\`) {
		return false
	}
	decoded, err := url.PathUnescape(dest)
	if err != nil || strings.Contains(decoded, `\`) || !strings.HasPrefix(path.Clean(decoded), attachmentPrefix) {
		return false
	}
	for seg := range strings.SplitSeq(decoded, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// images renders an image as <img> for an attachment, else as a link.
type images struct{}

func (images) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindImage, renderImage)
}

func renderImage(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	dest := util.EscapeHTML(util.URLEscape(n.Destination, true))
	alt := util.EscapeHTML(plainText(source, n))
	if isAttachment(string(n.Destination)) {
		_, _ = w.WriteString(`<img src="`)
		_, _ = w.Write(dest)
		_, _ = w.WriteString(`" alt="`)
		_, _ = w.Write(alt)
		_, _ = w.WriteString(`">`)
		return ast.WalkSkipChildren, nil
	}
	if len(alt) == 0 {
		alt = dest
	}
	// Inside a link the label alone keeps anchors from nesting.
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == ast.KindLink || p.Kind() == ast.KindAutoLink {
			_, _ = w.Write(alt)
			return ast.WalkSkipChildren, nil
		}
	}
	// bluemonday drops an unsafe href (and then the bare <a>), keeping
	// the label.
	_, _ = w.WriteString(`<a href="`)
	_, _ = w.Write(dest)
	_, _ = w.WriteString(`">`)
	_, _ = w.Write(alt)
	_, _ = w.WriteString(`</a>`)
	return ast.WalkSkipChildren, nil
}

// plainText is the text inside n, without markup: an image's alt text.
func plainText(source []byte, n ast.Node) []byte {
	var b []byte
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			b = append(b, t.Segment.Value(source)...)
			if t.SoftLineBreak() || t.HardLineBreak() {
				b = append(b, ' ')
			}
		case *ast.String:
			b = append(b, t.Value...)
		default:
			b = append(b, plainText(source, c)...)
		}
	}
	return b
}

// kindRef is the linker's inline node: a name, around the text (or code
// span) it was found in.
var kindRef = ast.NewNodeKind("Ref")

type refNode struct {
	ast.BaseInline
	name name
	code bool // around a code span
	// Set by Doc.HTML before each render.
	target Target
	git    string
}

func (n *refNode) Kind() ast.NodeKind { return kindRef }

func (n *refNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Value": n.name.value}, nil)
}

// refs renders a ref: a link when it has a target, a git span when it has
// a git kind, else nothing around its children, which render as they
// would without it.
type refs struct{}

func (refs) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindRef, renderRef)
}

func renderRef(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*refNode)
	switch {
	case n.target.Href != "":
		if !entering {
			_, _ = w.WriteString("</a>")
			break
		}
		_, _ = w.WriteString(`<a href="`)
		_, _ = w.Write(util.EscapeHTML(util.URLEscape([]byte(n.target.Href), false)))
		if n.target.Title != "" {
			_, _ = w.WriteString(`" title="`)
			_, _ = w.WriteString(template.HTMLEscapeString(n.target.Title))
		}
		_, _ = w.WriteString(`">`)
	case n.git != "" && gitRefRe.MatchString(n.name.value):
		if !entering {
			_, _ = w.WriteString("</span>")
			break
		}
		_, _ = w.WriteString(`<span data-git="`)
		_, _ = w.WriteString(n.git)
		_, _ = w.WriteString(`" data-git-ref="`)
		_, _ = w.WriteString(template.HTMLEscapeString(n.name.value))
		_, _ = w.WriteString(`">`)
	}
	return ast.WalkContinue, nil
}

// linker finds names in a parsed text (AA-R2, AA-R3): each run of plain
// text outside links, autolinks, images, raw HTML and code is cut into
// text and refs, and a code span that is one git name is wrapped in a ref.
// It moves text between nodes but never changes a segment's bytes, so the
// text renders as before.
type linker struct{}

func (linker) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	linkChildren(doc, reader.Source())
}

func linkChildren(p ast.Node, source []byte) {
	for c := p.FirstChild(); c != nil; {
		if t, ok := cuttable(c); ok {
			run := []*ast.Text{t}
			next := c.NextSibling()
			for last := t; !last.SoftLineBreak() && !last.HardLineBreak(); {
				nt, ok := cuttable(next)
				if !ok || nt.Segment.Start != last.Segment.Stop {
					break
				}
				run = append(run, nt)
				last, next = nt, nt.NextSibling()
			}
			linkRun(p, run, source)
			c = next
			continue
		}
		next := c.NextSibling()
		switch c.Kind() {
		case ast.KindLink, ast.KindAutoLink, ast.KindImage, ast.KindRawHTML, ast.KindText, ast.KindString:
		case ast.KindCodeSpan:
			linkCode(p, c, source)
		default:
			linkChildren(c, source)
		}
		c = next
	}
}

// cuttable is n as a text node the linker may cut: not raw, no padding.
func cuttable(n ast.Node) (*ast.Text, bool) {
	t, ok := n.(*ast.Text)
	if !ok || t.IsRaw() || t.Segment.Padding != 0 {
		return nil, false
	}
	return t, true
}

// linkRun replaces a run of adjacent text nodes with text and refs.
func linkRun(p ast.Node, run []*ast.Text, source []byte) {
	first, last := run[0], run[len(run)-1]
	base := first.Segment.Start
	spans := scan(string(source[base:last.Segment.Stop]))
	if len(spans) == 0 {
		return
	}
	textNode := func(start, stop int) *ast.Text {
		return ast.NewTextSegment(text.NewSegment(base+start, base+stop))
	}
	var nodes []ast.Node
	pos := 0
	for _, sp := range spans {
		if sp.start > pos {
			nodes = append(nodes, textNode(pos, sp.start))
		}
		r := &refNode{name: sp.name}
		r.AppendChild(r, textNode(sp.start, sp.end))
		nodes = append(nodes, r)
		pos = sp.end
	}
	end := last.Segment.Stop - base
	tail := textNode(pos, end)
	tail.SetSoftLineBreak(last.SoftLineBreak())
	tail.SetHardLineBreak(last.HardLineBreak())
	if pos < end || tail.SoftLineBreak() || tail.HardLineBreak() {
		nodes = append(nodes, tail)
	}
	for _, n := range nodes {
		p.InsertBefore(p, first, n)
	}
	for _, t := range run {
		p.RemoveChild(p, t)
	}
}

// linkCode wraps code span c in a ref when its content is one git name.
func linkCode(p, c ast.Node, source []byte) {
	var b strings.Builder
	for t := c.FirstChild(); t != nil; t = t.NextSibling() {
		tx, ok := t.(*ast.Text)
		if !ok {
			return
		}
		b.Write(tx.Segment.Value(source))
	}
	n := classifyCode(b.String())
	if n.kind == kindNone {
		return
	}
	r := &refNode{name: n, code: true}
	p.InsertBefore(p, c, r)
	p.RemoveChild(p, c)
	r.AppendChild(r, c)
}
