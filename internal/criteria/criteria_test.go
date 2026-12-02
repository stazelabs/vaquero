package criteria

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yuin/goldmark/ast"
	gparser "github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

func priors(items []Item) []Prior {
	var out []Prior
	for _, it := range items {
		out = append(out, Prior{it.Number, it.Text})
	}
	return out
}

func texts(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Text)
	}
	return out
}

func TestParseOnlyUnderHeading(t *testing.T) {
	body := "# Title\n\n## Acceptance criteria\n\n- one\n- two\n\n## Notes\n\n- not me\n\n### acceptance CRITERIA\n\n- three\n\n### Other\n\n- no\n"
	got := texts(Parse(body))
	want := []string{"one", "two", "three"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, it := range Parse(body) {
		if it.Number != 0 || it.Form != "line" {
			t.Errorf("item %+v: want Number 0, Form line", it)
		}
	}
}

func TestParseSectionEnds(t *testing.T) {
	// A deeper heading stays inside the section; a same-level one ends it.
	body := "### Acceptance criteria\n- a\n#### Sub\n- b\n### Next\n- c\n"
	if got, want := texts(Parse(body)), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	// A higher-level heading ends it too.
	body = "### Acceptance criteria\n- a\n## Up\n- c\n"
	if got, want := texts(Parse(body)), []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestParseIgnoresFences(t *testing.T) {
	body := "```\n## Acceptance criteria\n- fenced\n```\n\n## Notes\n- other\n"
	if got := Parse(body); len(got) != 0 {
		t.Fatalf("fenced heading parsed: %+v", got)
	}
	res := Mark(body, nil, 1)
	if res.Body != body || len(res.Items) != 0 || res.Next != 1 {
		t.Fatalf("fenced heading marked: %+v", res)
	}
	// A fence inside the section hides its list too.
	body = "## Acceptance criteria\n- real\n\n```\n- fake\n```\n"
	if got, want := texts(Parse(body)), []string{"real"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestListUnderOtherHeadingNeverMarked(t *testing.T) {
	body := "## Plan\n\n- a\n- b\n"
	res := Mark(body, nil, 1)
	if res.Body != body || len(res.Items) != 0 {
		t.Fatalf("marked a list under another heading: %+v", res)
	}
}

func TestMarkNumbersNewItems(t *testing.T) {
	res := Mark("## Acceptance criteria\n- a\n- b\n", nil, 1)
	if want := "## Acceptance criteria\n- AC-1: a\n- AC-2: b\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if res.Next != 3 || !reflect.DeepEqual(res.Added, []int64{1, 2}) || len(res.Removed) != 0 || len(res.Kept) != 0 {
		t.Fatalf("result %+v", res)
	}
	if len(res.Items) != 2 || res.Items[0].Number != 1 || res.Items[1].Number != 2 || res.Items[1].Text != "b" {
		t.Fatalf("items %+v", res.Items)
	}
}

func TestMarkKeepsMarkers(t *testing.T) {
	body := "## Acceptance criteria\n- AC-5: a\n- b\n"
	res := Mark(body, []Prior{{5, "a"}}, 6)
	if want := "## Acceptance criteria\n- AC-5: a\n- AC-6: b\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if !reflect.DeepEqual(res.Kept, []int64{5}) || !reflect.DeepEqual(res.Added, []int64{6}) || res.Next != 7 {
		t.Fatalf("result %+v", res)
	}
	// A reworded item that kept its marker keeps its number.
	res = Mark("## Acceptance criteria\n- AC-5: a2\n", []Prior{{5, "a"}}, 6)
	if !reflect.DeepEqual(res.Kept, []int64{5}) || len(res.Added) != 0 || len(res.Removed) != 0 {
		t.Fatalf("result %+v", res)
	}
}

func TestMarkStrippedMarkersMatchByText(t *testing.T) {
	body := "## Acceptance criteria\n- a\n- b2\n"
	res := Mark(body, []Prior{{1, "a"}, {2, "b"}}, 3)
	if want := "## Acceptance criteria\n- AC-1: a\n- AC-3: b2\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if !reflect.DeepEqual(res.Removed, []int64{2}) || !reflect.DeepEqual(res.Added, []int64{3}) || !reflect.DeepEqual(res.Kept, []int64{1}) || res.Next != 4 {
		t.Fatalf("result %+v", res)
	}
}

func TestMarkMatchFoldsUnicodeAndSpace(t *testing.T) {
	prior := []Prior{{1, "caf\u0065\u0301  au   lait"}}
	res := Mark("## Acceptance criteria\n- caf\u00e9 au lait\n", prior, 2)
	if !strings.Contains(res.Body, "AC-1: ") || len(res.Added) != 0 || res.Next != 2 {
		t.Fatalf("result %+v", res)
	}
}

func TestMarkDuplicatePriorTextReusedOnce(t *testing.T) {
	res := Mark("## Acceptance criteria\n- a\n- a\n", []Prior{{1, "a"}}, 2)
	if want := "## Acceptance criteria\n- AC-1: a\n- AC-2: a\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
}

func TestMarkLegacyCheckboxes(t *testing.T) {
	res := Mark("## Acceptance criteria\n- [x] a\n- [ ] b\n", nil, 1)
	if want := "## Acceptance criteria\n- AC-1: a\n- AC-2: b\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if res.Items[0].Checked == nil || !*res.Items[0].Checked || res.Items[1].Checked == nil || *res.Items[1].Checked {
		t.Fatalf("checked %+v", res.Items)
	}
	// A checkbox after a marker is kept as text.
	res = Mark("## Acceptance criteria\n- AC-1: [x] a\n", []Prior{{1, "[x] a"}}, 2)
	if res.Body != "## Acceptance criteria\n- AC-1: [x] a\n" || res.Items[0].Checked != nil {
		t.Fatalf("result %+v", res)
	}
}

const gwtBody = "## Acceptance criteria\n\n- AC-4: Export includes attachments\n  Given a ticket with two attachments\n  When the owner exports\n  Then the archive holds both files\n- plain\n"

func TestMarkGivenWhenThen(t *testing.T) {
	items := Parse(gwtBody)
	if len(items) != 2 {
		t.Fatalf("items %+v", items)
	}
	g := items[0]
	wantText := "Export includes attachments\nGiven a ticket with two attachments\nWhen the owner exports\nThen the archive holds both files"
	if g.Number != 4 || g.Form != "gwt" || g.Text != wantText {
		t.Fatalf("gwt item %+v", g)
	}
	if items[1].Form != "line" || items[1].Text != "plain" {
		t.Fatalf("plain item %+v", items[1])
	}
	res := Mark(gwtBody, []Prior{{4, wantText}}, 5)
	if want := strings.Replace(gwtBody, "- plain", "- AC-5: plain", 1); res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	// An unmarked gwt item keeps its continuation lines and gets a marker.
	res = Mark("## Acceptance criteria\n- Export\n  given x\n  AND y\n", nil, 1)
	if want := "## Acceptance criteria\n- AC-1: Export\n  given x\n  AND y\n"; res.Body != want || res.Items[0].Form != "gwt" {
		t.Fatalf("result %+v", res)
	}
}

func TestMarkNestedListsUntouched(t *testing.T) {
	body := "## Acceptance criteria\n- a\n  - nested\n  - nested two\n- b\n"
	res := Mark(body, nil, 1)
	if want := "## Acceptance criteria\n- AC-1: a\n  - nested\n  - nested two\n- AC-2: b\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if got := texts(res.Items); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("items %q", got)
	}
}

func TestMarkIdempotent(t *testing.T) {
	for _, body := range []string{
		"## Acceptance criteria\n- a\n- [x] b\n  - n\n- c\n  Given g\n  Then t\n",
		"# T\n\ntext\n\n## Acceptance criteria\n\n1. one\n2. two\n\n## Other\n- x\n",
		"## Acceptance criteria\n- AC-1: a\n- AC-1: a again\n- AC-0: zero\n- [ ]\n- \n",
	} {
		first := Mark(body, nil, 1)
		second := Mark(first.Body, priors(first.Items), first.Next)
		if second.Body != first.Body || len(second.Added) != 0 || second.Next != first.Next {
			t.Errorf("not idempotent for %q:\nfirst  %+v\nsecond %+v", body, first, second)
		}
	}
}

func TestMarkDuplicateAndBadMarkers(t *testing.T) {
	res := Mark("## Acceptance criteria\n- AC-1: a\n- AC-1: b\n- AC-0: c\n", []Prior{{1, "a"}}, 2)
	seen := map[int64]bool{}
	for _, it := range res.Items {
		if it.Number < 1 || seen[it.Number] {
			t.Fatalf("bad numbers: %+v", res.Items)
		}
		seen[it.Number] = true
	}
	if res.Items[0].Number != 1 || res.Items[1].Number != 2 || res.Items[2].Number != 3 || res.Next != 4 {
		t.Fatalf("result %+v", res)
	}
	if want := "## Acceptance criteria\n- AC-1: a\n- AC-2: b\n- AC-3: c\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
}

func TestMarkCRLF(t *testing.T) {
	body := "## Acceptance criteria\r\n\r\n- a\r\n- [x] b\r\n  Given g\r\n\r\ntail\r\n"
	res := Mark(body, nil, 1)
	if want := "## Acceptance criteria\r\n\r\n- AC-1: a\r\n- AC-2: b\r\n  Given g\r\n\r\ntail\r\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if res.Items[1].Text != "b\nGiven g" {
		t.Fatalf("items %+v", res.Items)
	}
}

func TestMarkNoHeadingReturnsBody(t *testing.T) {
	body := "just text\n- a\n"
	res := Mark(body, nil, 4)
	if res.Body != body || len(res.Items) != 0 || res.Next != 4 {
		t.Fatalf("result %+v", res)
	}
	// Prior criteria with no section left are all removed.
	res = Mark(body, []Prior{{1, "x"}}, 4)
	if !reflect.DeepEqual(res.Removed, []int64{1}) {
		t.Fatalf("result %+v", res)
	}
}

func TestMarkRewrittenWholeBody(t *testing.T) {
	// An agent rewrote the description with markers stripped and one item reworded.
	prior := []Prior{{1, "one"}, {2, "two"}, {3, "three"}}
	body := "## Acceptance criteria\n- one\n- two reworded\n- three\n"
	res := Mark(body, prior, 4)
	if want := "## Acceptance criteria\n- AC-1: one\n- AC-4: two reworded\n- AC-3: three\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if !reflect.DeepEqual(res.Removed, []int64{2}) || !reflect.DeepEqual(res.Added, []int64{4}) || !reflect.DeepEqual(res.Kept, []int64{1, 3}) {
		t.Fatalf("result %+v", res)
	}
}

func TestNormalize(t *testing.T) {
	if got := Normalize("  caf\u0065\u0301 \t au\n lait "); got != "caf\u00e9 au lait" {
		t.Fatalf("got %q", got)
	}
}

func TestMarkForeignMarkerNeverReusesANumber(t *testing.T) {
	// AC-2 was removed earlier; next is 4. An agent re-adds it by hand.
	prior := []Prior{{1, "a"}, {3, "c"}}
	res := Mark("## Acceptance criteria\n- AC-1: a\n- AC-2: b\n- AC-3: c\n", prior, 4)
	if want := "## Acceptance criteria\n- AC-1: a\n- AC-4: b\n- AC-3: c\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if !reflect.DeepEqual(res.Added, []int64{4}) || !reflect.DeepEqual(res.Kept, []int64{1, 3}) || res.Next != 5 {
		t.Fatalf("result %+v", res)
	}
	// Markers at or above next stay (an import).
	res = Mark("## Acceptance criteria\n- AC-7: x\n", prior, 4)
	if res.Items[0].Number != 7 || res.Next != 8 {
		t.Fatalf("result %+v", res)
	}
}

func TestMarkForeignMarkerMatchesVanishedByText(t *testing.T) {
	// A re-typed AC-9 whose text equals the vanished AC-1 becomes AC-1.
	prior := []Prior{{1, "a"}, {2, "b"}}
	res := Mark("## Acceptance criteria\n- AC-9: a\n- AC-2: b\n", prior, 10)
	if want := "## Acceptance criteria\n- AC-1: a\n- AC-2: b\n"; res.Body != want {
		t.Fatalf("body %q, want %q", res.Body, want)
	}
	if len(res.Added) != 0 || !reflect.DeepEqual(res.Kept, []int64{1, 2}) || res.Next != 10 {
		t.Fatalf("result %+v", res)
	}
}

func TestParserPanicIsNoCriteria(t *testing.T) {
	// goldmark v1.8.2 panicked on "> \t`" (VAQ-333); a parser bug on some input
	// must never fail a save. The stand-in parser panics on "!".
	old := parser
	t.Cleanup(func() { parser = old })
	parser = gparser.NewParser(
		gparser.WithBlockParsers(gparser.DefaultBlockParsers()...),
		gparser.WithInlineParsers(append(gparser.DefaultInlineParsers(), util.Prioritized(panicky{}, 0))...),
		gparser.WithParagraphTransformers(gparser.DefaultParagraphTransformers()...),
	)
	body := "> a !b"
	if got := Parse(body); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if res := Mark(body, nil, 1); res.Body != body || res.Next != 1 || !res.Unparsed {
		t.Fatalf("result %+v", res)
	}
	// The criteria a ticket had stay: nothing removed.
	res := Mark(body, []Prior{{1, "a"}, {2, "b"}}, 3)
	if res.Body != body || res.Next != 3 || !res.Unparsed || !reflect.DeepEqual(res.Kept, []int64{1, 2}) ||
		len(res.Removed) != 0 || len(res.Added) != 0 || len(res.Items) != 0 {
		t.Fatalf("result %+v", res)
	}
}

// panicky is an inline parser that panics on "!", standing in for a parser
// bug on some input.
type panicky struct{}

func (panicky) Trigger() []byte { return []byte{'!'} }
func (panicky) Parse(ast.Node, text.Reader, gparser.Context) ast.Node {
	panic("parser bug")
}

// VAQ-339: a hand-typed marker far above next is foreign and renumbered;
// one within FarAbove keeps its number.
func TestMarkFarAboveNextIsForeign(t *testing.T) {
	res := Mark("## Acceptance criteria\n- AC-999999999: a\n", nil, 3)
	if want := "## Acceptance criteria\n- AC-3: a\n"; res.Body != want || res.Next != 4 {
		t.Fatalf("body %q next %d, want %q next 4", res.Body, res.Next, want)
	}
	res = Mark("## Acceptance criteria\n- AC-1003: a\n", nil, 3)
	if want := "## Acceptance criteria\n- AC-1003: a\n"; res.Body != want || res.Next != 1004 {
		t.Fatalf("within FarAbove: body %q next %d", res.Body, res.Next)
	}
	res = Mark("## Acceptance criteria\n- AC-1004: a\n", nil, 3)
	if want := "## Acceptance criteria\n- AC-3: a\n"; res.Body != want {
		t.Fatalf("just past FarAbove: body %q", res.Body)
	}
}
