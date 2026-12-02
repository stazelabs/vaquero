package markdown

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// The linker (VAQ-226, AA-R1 to AA-R4). Parse finds the names a text holds
// as it is parsed; Found lists the ones a page looks up in the database
// (ticket keys, project keys, decision ids); HTML renders the text with
// each name the page resolved as a link and, when the page takes them,
// each git name (path, commit, branch, tag) as a span that app.js asks
// about after the page loads. A name with no target is the text it was:
// the linker never adds, drops or changes a character a reader sees, and
// never links inside a code block, a link, an autolink, an image or raw
// HTML. A code span links only when it is exactly one git name (AA-R3).

// Target is where a resolved name links: a page of the app (a path starting
// with a single /) and the link's title.
type Target struct{ Href, Title string }

// Links are a page's resolved names. Keys are as Found lists them: a
// ticket key normalised ("VAQ-12"), a project key, a decision id.
type Links struct {
	Tickets, Projects, Decisions map[string]Target
	Git                          bool // render git names as spans for the after-load lookup (AA-R4)
}

// Found is what a text names that the database resolves, each distinct and
// in the order first named. Projects also holds the project of a branch
// named like vaq-12-slug, which is a branch only when that project exists.
type Found struct{ Tickets, Projects, Decisions []string }

// Doc is a parsed text, ready to render with a page's links. HTML may be
// called more than once and from more than one goroutine.
type Doc struct {
	mu     sync.Mutex
	source []byte
	root   ast.Node // nil for blank input, or when the parser failed
	failed bool     // the parser failed: HTML shows the text as written
}

// Parse parses src and finds its names. When the parser fails on src the
// Doc finds no names and renders the text as written (VAQ-333).
func Parse(src string) *Doc {
	d := &Doc{source: []byte(src)}
	if strings.TrimSpace(src) != "" {
		func() {
			defer func() {
				if recover() != nil {
					d.root, d.failed = nil, true
				}
			}()
			d.root = md.Parser().Parse(text.NewReader(d.source))
		}()
	}
	return d
}

// Found lists the database names in the text, outside code and links.
func (d *Doc) Found() Found {
	var f founder
	if d.root == nil {
		return f.Found
	}
	_ = ast.Walk(d.root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if r, ok := n.(*refNode); ok && entering && !r.code {
			f.add(r.name)
		}
		return ast.WalkContinue, nil
	})
	return f.Found
}

// HTML renders the text, sanitized, with l's names linked. Blank input
// renders as "".
func (d *Doc) HTML(l Links) (out template.HTML) {
	if d.failed {
		return asWritten(string(d.source))
	}
	if d.root == nil {
		return ""
	}
	defer func() {
		if recover() != nil {
			out = asWritten(string(d.source))
		}
	}()
	d.mu.Lock()
	defer d.mu.Unlock()
	_ = ast.Walk(d.root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if r, ok := n.(*refNode); ok && entering {
			r.target, r.git = r.name.resolve(l)
		}
		return ast.WalkContinue, nil
	})
	var b bytes.Buffer
	if err := md.Renderer().Render(&b, d.source, d.root); err != nil {
		return template.HTML(template.HTMLEscapeString(string(d.source)))
	}
	return template.HTML(policy.SanitizeBytes(b.Bytes())) //nolint:gosec // sanitized above
}

// Piece is part of a plain sentence: text, a resolved link, or a git name.
// Text is always what the sentence said there.
type Piece struct{ Text, Href, Title, Git, Ref string }

// FindText is Found for a plain sentence.
func FindText(s string) Found {
	var f founder
	for _, sp := range scan(s) {
		f.add(sp.name)
	}
	return f.Found
}

// LinkText cuts a plain sentence into pieces, the names l resolves linked
// and, with l.Git, git names marked. It skips nothing, since a sentence has
// no code: pass it only text that isn't a link already.
func LinkText(s string, l Links) []Piece {
	var out []Piece
	plain := func(t string) {
		if t == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].Href == "" && out[n-1].Git == "" {
			out[n-1].Text += t
			return
		}
		out = append(out, Piece{Text: t})
	}
	pos := 0
	for _, sp := range scan(s) {
		t, git := sp.name.resolve(l)
		switch {
		case t.Href != "":
			plain(s[pos:sp.start])
			out = append(out, Piece{Text: s[sp.start:sp.end], Href: t.Href, Title: t.Title})
		case git != "":
			plain(s[pos:sp.start])
			out = append(out, Piece{Text: s[sp.start:sp.end], Git: git, Ref: sp.name.value})
		default:
			continue
		}
		pos = sp.end
	}
	plain(s[pos:])
	return out
}

// founder collects Found's lists without repeats.
type founder struct {
	Found
	seen map[string]bool
}

func (f *founder) add(n name) {
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	put := func(list *[]string, prefix, v string) {
		if v == "" || f.seen[prefix+v] {
			return
		}
		f.seen[prefix+v] = true
		*list = append(*list, v)
	}
	switch n.kind {
	case kindTicket:
		put(&f.Tickets, "t:", n.value)
	case kindDecision:
		put(&f.Decisions, "d:", n.value)
	case kindProject:
		put(&f.Projects, "p:", n.value)
	case kindKeyBranch:
		put(&f.Projects, "p:", n.project)
	}
}

// The name grammar (AA-R2).

type kind uint8

const (
	kindNone      kind = iota
	kindTicket         // VAQ-12; value normalised
	kindDecision       // a ULID
	kindTag            // v0.1.10
	kindCommit         // 8df9fa1
	kindBranch         // run-v, or in a code span any ref name
	kindKeyBranch      // vaq-12-slug: a branch when project VAQ exists
	kindPath           // docs/a.md#intro, README.md
	kindProject        // VAQ, when it exists
)

// name is a name found in text: its kind and the value it resolves by.
type name struct {
	kind    kind
	value   string // the ticket key normalised, the id, the key, or the git ref
	project string // kindKeyBranch: the project key it needs
}

var (
	ticketRe   = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})-0*([1-9][0-9]{0,17})$`)
	decisionRe = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)
	tagRe      = regexp.MustCompile(`^v[0-9]+(?:\.[0-9]+){1,3}(?:[-+][0-9A-Za-z.+-]+)?$`)
	commitRe   = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	runRe      = regexp.MustCompile(`^run-[a-z0-9]+$`)
	keyBranch  = regexp.MustCompile(`^([a-z][a-z0-9]{1,9})-[0-9]+(?:-[a-z0-9]+)*$`)
	projectRe  = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	anchorRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
	bareFileRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]+\.[A-Za-z][A-Za-z0-9]*$`)
	lineSuffix = regexp.MustCompile(`:[0-9]+(?:-[0-9]+)?$`)
	// gitRefRe is what a data-git-ref may hold (AA-R4): no control
	// character, quote, < > & or backslash, 1 to 4,200 characters (in
	// repeats of at most 1,000, regexp's limit). The policy holds the same.
	gitRefRe = func() *regexp.Regexp {
		const c = "[^\x00-\x1f\x7f-\u009f\"'<>&\\\\]"
		return regexp.MustCompile("^" + c + "{1,1000}" + c + "{0,1000}" + c + "{0,1000}" + c + "{0,1000}" + c + "{0,200}$")
	}()
	gitKinds = regexp.MustCompile(`^(?:path|commit|branch|tag)$`)
)

// isCut reports whether r ends a token.
func isCut(r rune) bool {
	switch r {
	case '(', ')', '[', ']', '{', '}', '<', '>', '"', '\'', ',':
		return true
	}
	return unicode.IsSpace(r)
}

// span is a name at s[start:end].
type span struct {
	start, end int
	name       name
}

// scan finds the names in s, in order.
func scan(s string) []span {
	var out []span
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		tok := trimTail(s[start:end])
		if n := classify(tok); n.kind != kindNone {
			out = append(out, span{start: start, end: start + len(tok), name: n})
		}
		start = -1
	}
	for i, r := range s {
		if isCut(r) {
			flush(i)
			continue
		}
		if start < 0 {
			start = i
		}
	}
	flush(len(s))
	return out
}

// trimTail drops the trailing . ; : ! ? and :N or :N-M a name ends on.
func trimTail(tok string) string {
	for {
		t := strings.TrimRight(tok, ".;:!?")
		if loc := lineSuffix.FindStringIndex(t); loc != nil {
			t = t[:loc[0]]
		}
		if t == tok {
			return t
		}
		tok = t
	}
}

// classify is a token's kind under AA-R2, the first that matches.
func classify(tok string) name {
	if tok == "" || strings.ContainsAny(tok, "&\\`") {
		return name{}
	}
	if m := ticketRe.FindStringSubmatch(tok); m != nil {
		return name{kind: kindTicket, value: m[1] + "-" + m[2]}
	}
	if decisionRe.MatchString(tok) {
		return name{kind: kindDecision, value: tok}
	}
	if tagRe.MatchString(tok) && gitread.ValidRev(tok) {
		return name{kind: kindTag, value: tok}
	}
	if commitRe.MatchString(tok) && strings.ContainsAny(tok, "0123456789") && strings.ContainsAny(tok, "abcdef") {
		return name{kind: kindCommit, value: tok}
	}
	if runRe.MatchString(tok) {
		return name{kind: kindBranch, value: tok}
	}
	if m := keyBranch.FindStringSubmatch(tok); m != nil {
		return name{kind: kindKeyBranch, value: tok, project: strings.ToUpper(m[1])}
	}
	if p, ok := pathName(tok); ok {
		return name{kind: kindPath, value: p}
	}
	if projectRe.MatchString(tok) {
		return name{kind: kindProject, value: tok}
	}
	return name{}
}

// pathName is tok as a repo path: one with a / and no //, or a bare file
// name whose stem has two characters or more and whose extension starts
// with a letter, either with an optional #anchor. A leading ./ is dropped.
func pathName(tok string) (string, bool) {
	p, anchor, hasAnchor := strings.Cut(tok, "#")
	if hasAnchor && !anchorRe.MatchString(anchor) {
		return "", false
	}
	p = strings.TrimPrefix(p, "./")
	slashed := strings.Contains(p, "/") && !strings.Contains(p, "//")
	if !slashed && !bareFileRe.MatchString(p) {
		return "", false
	}
	if !slashed && strings.Index(p, ".") < 2 {
		return "", false
	}
	if !gitread.ValidPath(p) {
		return "", false
	}
	if hasAnchor {
		p += "#" + anchor
	}
	if !gitRefRe.MatchString(p) {
		return "", false
	}
	return p, true
}

// classifyCode is a code span's git name (AA-R3): its whole trimmed
// content as one path, commit, tag or branch (any ref name git takes).
// Ticket keys, project keys and decision ids in code stay plain.
func classifyCode(content string) name {
	c := strings.TrimSpace(content)
	if c == "" || strings.IndexFunc(c, isCut) >= 0 {
		return name{}
	}
	if loc := lineSuffix.FindStringIndex(c); loc != nil {
		c = c[:loc[0]]
	}
	n := classify(c)
	switch n.kind {
	case kindTicket, kindDecision, kindProject:
		return name{}
	case kindKeyBranch:
		return name{kind: kindBranch, value: n.value}
	case kindNone:
		if gitread.ValidRev(c) && gitRefRe.MatchString(c) && !strings.ContainsAny(c, "&\\`") {
			return name{kind: kindBranch, value: c}
		}
	}
	return n
}

// resolve is where n leads on a page with l: a target, or a git span's
// kind, or neither.
func (n name) resolve(l Links) (Target, string) {
	var t Target
	switch n.kind {
	case kindTicket:
		t = l.Tickets[n.value]
	case kindDecision:
		t = l.Decisions[n.value]
	case kindProject:
		t = l.Projects[n.value]
	case kindKeyBranch:
		if _, ok := l.Projects[n.project]; ok && l.Git {
			return Target{}, "branch"
		}
		return Target{}, ""
	case kindTag:
		return Target{}, gitKind(l, "tag")
	case kindCommit:
		return Target{}, gitKind(l, "commit")
	case kindBranch:
		return Target{}, gitKind(l, "branch")
	case kindPath:
		return Target{}, gitKind(l, "path")
	}
	if !localHref(t.Href) {
		return Target{}, ""
	}
	return t, ""
}

// localHref reports whether href is a page of the app: it starts with one
// / not followed by / or \, and holds no C0 control, DEL or C1 control
// anywhere (a browser drops tab, CR and LF from a URL, so "/\t/x" would
// become "//x", another site).
func localHref(href string) bool {
	if len(href) == 0 || href[0] != '/' || strings.HasPrefix(href, "//") || strings.HasPrefix(href, `/\`) {
		return false
	}
	for _, r := range href {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	return true
}

func gitKind(l Links, k string) string {
	if !l.Git {
		return ""
	}
	return k
}
