// Package criteria parses and marks a ticket's acceptance criteria (VAQ-331).
//
// A ticket's criteria are the top-level list items under a heading named
// "Acceptance criteria" (any level, any case, until the next heading of the
// same or a higher level). Nothing else in a body is read or written: a
// heading or list inside a fenced code block, or a list under another
// heading, is never a criterion. goldmark gives the structure (heading
// levels, fences, each item's first line); edits are byte ranges on the
// original text, so nothing else in the body changes, line endings included.
//
// Mark gives each item without a marker the ticket's next number and writes
// "AC-{n}: " right after its list bullet. An item the save stripped of its
// marker takes back the number of a prior criterion whose marker vanished and
// whose text, folded by Normalize, equals its own, once per prior. A leading
// "[ ] " or "[x] " on an unmarked item is dropped and reported as Checked (a
// task list written before criteria were tracked); after a marker it is text.
// A marker that repeats an earlier one in the body, or whose number is not a
// positive number, is rewritten with a fresh number, so every number in a
// body is unique. A body with no such heading comes back unchanged; its
// priors are all Removed. Mark is idempotent. The package is pure: core calls
// it on every description save and owns what the numbers mean.
package criteria

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"golang.org/x/text/unicode/norm"
)

// Item is one criterion as written in a body.
type Item struct {
	// Number is the AC-n marker, 0 for an unmarked item.
	Number int64
	// Text is the item's first line after its marker; a gwt item's Text also
	// holds its continuation lines, joined by "\n".
	Text string
	// Form is "line" or "gwt" (continuation lines starting with Given,
	// When, Then or And).
	Form string
	// Checked is a legacy [x] (true) or [ ] (false) seen on an unmarked item;
	// nil otherwise.
	Checked *bool
}

// Prior is a criterion the ticket had before this save.
type Prior struct {
	Number int64
	Text   string
}

// Result is what Mark made of a body.
type Result struct {
	// Body is the marked text.
	Body string
	// Items are the criteria in Body, in order, all numbered.
	Items []Item
	// Added are numbers given in this save that no prior holds: new
	// criteria, in the order of the text. Reused numbers are Kept.
	Added []int64
	// Removed are prior numbers no item carries any more, ascending.
	Removed []int64
	// Kept are prior numbers an item still carries, in the order of the text.
	Kept []int64
	// Next is the ticket's next number after this save.
	Next int64
	// Unparsed is true when the parser couldn't read the body: Body and Next
	// are unchanged, Items is empty, every prior is Kept and nothing is Added
	// or Removed, so the caller leaves the criteria alone.
	Unparsed bool
}

var (
	markerRE   = regexp.MustCompile(`^AC-(\d+):(?: |$)`)
	checkboxRE = regexp.MustCompile(`^\[([ xX])\](?: +|$)`)
	gwtRE      = regexp.MustCompile(`(?i)^(?:given|when|then|and)\b`)
)

// maxNumber keeps numbers far from overflow; a larger marker is not one.
const maxNumber = 1 << 40

// Normalize folds text for matching: NFC, and runs of white space as one space.
func Normalize(s string) string {
	return strings.Join(strings.FieldsFunc(norm.NFC.String(s), unicode.IsSpace), " ")
}

// raw is an item as found, with where to edit it.
type raw struct {
	Item
	hasMarker bool
	numStart  int // marker digits, when hasMarker
	numEnd    int
	start     int // where the item's text begins (its marker, if any)
	cbLen     int // legacy checkbox bytes at start, unmarked only
}

var parser = goldmark.DefaultParser()

// Parse returns the criteria in body, with Number 0 for an unmarked item.
func Parse(body string) []Item {
	raws, _ := scan(body)
	items := make([]Item, len(raws))
	for i, r := range raws {
		items[i] = r.Item
	}
	return items
}

func scan(body string) (out []raw, ok bool) {
	// A parser bug on some input (goldmark v1.8.2 panicked on a tab after a
	// blockquote marker before a fence, VAQ-333) leaves the body unread: ok
	// is false.
	defer func() {
		if recover() != nil {
			out, ok = nil, false
		}
	}()
	src := []byte(body)
	doc := parser.Parse(text.NewReader(src))
	inSection, level := false, 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.Heading:
			if inSection && n.Level <= level {
				inSection = false
			}
			if isCriteriaHeading(n, src) {
				inSection, level = true, n.Level
			}
		case *ast.List:
			if !inSection {
				continue
			}
			for li := n.FirstChild(); li != nil; li = li.NextSibling() {
				if r, ok := scanItem(li, src); ok {
					out = append(out, r)
				}
			}
		}
	}
	return out, true
}

func isCriteriaHeading(h *ast.Heading, src []byte) bool {
	var b strings.Builder
	_ = ast.Walk(h, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Text:
			b.Write(n.Segment.Value(src))
		case *ast.String:
			b.Write(n.Value)
		}
		return ast.WalkContinue, nil
	})
	return strings.ToLower(strings.Join(strings.Fields(b.String()), " ")) == "acceptance criteria"
}

// scanItem reads one list item whose first block is a paragraph.
func scanItem(li ast.Node, src []byte) (raw, bool) {
	first := li.FirstChild()
	if first == nil {
		return raw{}, false
	}
	switch first.(type) {
	case *ast.Paragraph, *ast.TextBlock:
	default:
		return raw{}, false
	}
	lines := first.Lines()
	if lines.Len() == 0 {
		return raw{}, false
	}
	seg := lines.At(0)
	line := strings.TrimRight(string(seg.Value(src)), " \t\r\n")
	r := raw{start: seg.Start}
	rest := line
	if m := markerRE.FindStringSubmatchIndex(line); m != nil {
		r.hasMarker = true
		r.numStart, r.numEnd = seg.Start+m[2], seg.Start+m[3]
		if n, err := strconv.ParseInt(line[m[2]:m[3]], 10, 64); err == nil && n >= 1 && n < maxNumber {
			r.Number = n
		}
		rest = line[m[1]:]
	} else if m := checkboxRE.FindStringSubmatchIndex(line); m != nil {
		checked := line[m[2]] != ' '
		r.Checked = &checked
		r.cbLen = m[1]
		rest = line[m[1]:]
	}
	if rest == "" && !r.hasMarker {
		return raw{}, false
	}
	r.Form = "line"
	r.Text = strings.TrimSpace(rest)
	if lines.Len() > 1 {
		var cont []string
		for i := 1; i < lines.Len(); i++ {
			s := lines.At(i)
			cont = append(cont, strings.TrimSpace(string(s.Value(src))))
		}
		if gwtRE.MatchString(cont[0]) {
			r.Form = "gwt"
			r.Text = strings.Join(append([]string{r.Text}, cont...), "\n")
		}
	}
	return r, true
}

type edit struct {
	from, to int
	with     string
}

// FarAbove is how far above a ticket's next number a new marker may be and
// keep its number; past it the marker is foreign.
const FarAbove = 1000

// Mark numbers the criteria in body that have no marker and returns the
// marked body. prior are the ticket's criteria before this save; next is its
// next number, which must be below the marker ceiling (1<<40). A marker that
// is not in prior and is below next is foreign (its number was removed or
// never given), and so is one more than FarAbove above next (typed by hand,
// it would push next toward the ceiling, VAQ-339): it is treated as unmarked, so it may take back a vanished
// prior's number by text, else gets a fresh one. Only a plain item's first
// line is its Text: lazy continuation lines of a line-form item are not part
// of it.
func Mark(body string, prior []Prior, next int64) Result {
	if next < 1 {
		next = 1
	}
	raws, ok := scan(body)
	if !ok {
		res := Result{Body: body, Next: next, Unparsed: true}
		for _, p := range prior {
			res.Kept = append(res.Kept, p.Number)
		}
		return res
	}
	// A marker the ticket never had, below next, names a number that was used
	// and removed or never given: it is foreign and renumbered. Markers at or
	// above next (an import, a fresh body) stay, unless far above it.
	priorNums := map[int64]bool{}
	for _, p := range prior {
		priorNums[p.Number] = true
	}
	given := next
	foreign := func(r raw) bool {
		return r.hasMarker && r.Number > 0 && !priorNums[r.Number] && (r.Number < given || r.Number-given > FarAbove)
	}
	// Numbers already in the body stay clear of new ones.
	present := map[int64]bool{}
	for _, r := range raws {
		if r.hasMarker && r.Number > 0 && !foreign(r) {
			present[r.Number] = true
			next = max(next, r.Number+1)
		}
	}
	// Priors whose marker vanished can be taken back by an unmarked item.
	type vanished struct {
		number int64
		text   string
		used   bool
	}
	var gone []*vanished
	for _, p := range prior {
		if !present[p.Number] {
			gone = append(gone, &vanished{number: p.Number, text: Normalize(p.Text)})
		}
	}

	res := Result{Items: make([]Item, 0, len(raws))}
	var edits []edit
	seen := map[int64]bool{}
	var kept []int64
	for _, r := range raws {
		if r.hasMarker && r.Number > 0 && !seen[r.Number] && !foreign(r) {
			seen[r.Number] = true
		} else {
			// Unmarked, or a marker that repeats one or isn't a number.
			n := int64(0)
			if !r.hasMarker || foreign(r) {
				t := Normalize(r.Text)
				for _, g := range gone {
					if !g.used && !seen[g.number] && g.text == t {
						g.used, n = true, g.number
						break
					}
				}
			}
			if n == 0 {
				n = next
				next++
			}
			seen[n] = true
			r.Number = n
			switch {
			case r.hasMarker:
				edits = append(edits, edit{r.numStart, r.numEnd, strconv.FormatInt(n, 10)})
			default:
				edits = append(edits, edit{r.start, r.start + r.cbLen, "AC-" + strconv.FormatInt(n, 10) + ": "})
			}
		}
		if priorNums[r.Number] {
			kept = append(kept, r.Number)
		} else {
			res.Added = append(res.Added, r.Number)
		}
		res.Items = append(res.Items, r.Item)
	}
	res.Kept = kept
	for _, p := range prior {
		if !seen[p.Number] {
			res.Removed = append(res.Removed, p.Number)
		}
	}
	slices.Sort(res.Removed)
	res.Removed = slices.Compact(res.Removed)
	res.Next = next

	b := []byte(body)
	for _, e := range slices.Backward(edits) {
		b = slices.Replace(b, e.from, e.to, []byte(e.with)...)
	}
	res.Body = string(b)
	return res
}
