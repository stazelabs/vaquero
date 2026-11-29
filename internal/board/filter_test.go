package board_test

import (
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stazelabs/vaquero/internal/board"
)

// Review Focus 1: odd query values never panic and become "any" or a value
// that simply matches nothing.
func TestParseFilterOddInput(t *testing.T) {
	cases := map[string]board.Filter{
		"":                         {Priority: -1},
		"priority=9":               {Priority: -1},
		"priority=x":               {Priority: -1},
		"priority=-1":              {Priority: -1},
		"priority=0":               {Priority: 0},
		"priority=2&priority=3":    {Priority: 2},
		"mine=1&agents=yes":        {Mine: true, Agents: true, Priority: -1},
		"mine=0":                   {Priority: -1},
		"milestone=garbage":        {Milestone: "garbage", Priority: -1},
		"milestone=none":           {Milestone: "none", Priority: -1},
		"tag=%20UI%20":             {Tag: "UI", Priority: -1},
		"assignee=abc&unknown=zzz": {Assignee: "abc", Priority: -1},
	}
	for raw, want := range cases {
		q, _ := url.ParseQuery(raw)
		if got := board.ParseFilter(q); !reflect.DeepEqual(got, want) {
			t.Errorf("%q → %+v, want %+v", raw, got, want)
		}
	}
	long := url.Values{"tag": {strings.Repeat("x", 500)}}
	if f := board.ParseFilter(long); len(f.Tag) > 100 {
		t.Errorf("tag kept at %d characters", len(f.Tag))
	}
}

func TestFilterRoundTrip(t *testing.T) {
	f := board.Filter{Mine: true, Tag: "ui", Priority: 2, Milestone: "none", Assignee: "a1"}
	if got := board.ParseFilter(f.Query()); !reflect.DeepEqual(got, f) {
		t.Fatalf("%+v → %v → %+v", f, f.Query().Encode(), got)
	}
	if (board.Filter{Priority: -1}).Query().Encode() != "" {
		t.Fatal("empty filter has a query")
	}
}

func TestFilterWith(t *testing.T) {
	f := board.Filter{Priority: -1}.With("tag", "ui").With("priority", "1")
	if f.Tag != "ui" || f.Priority != 1 || !f.Active() {
		t.Fatalf("%+v", f)
	}
	f = f.With("tag", "").With("priority", "")
	if f.Active() {
		t.Fatalf("still active: %+v", f)
	}
	if !(board.Filter{Priority: -1}).With("mine", "1").Mine {
		t.Fatal("mine")
	}
}

// Filter values are cut to 100 characters, never mid-character.
func TestParseFilterClipsCharacters(t *testing.T) {
	for _, v := range []string{strings.Repeat("é", 101), strings.Repeat("🐄", 101), strings.Repeat("a", 99) + "éé"} {
		f := board.ParseFilter(url.Values{"tag": {v}})
		if n := len([]rune(f.Tag)); n != 100 || !utf8.ValidString(f.Tag) || !strings.HasPrefix(v, f.Tag) {
			t.Errorf("%q: %d characters, %q", v[:8], n, f.Tag)
		}
	}
}

// category narrows to one status category; anything else means any.
func TestParseFilterCategory(t *testing.T) {
	for raw, want := range map[string]string{"category=done": "done", "category=in_review": "in_review", "category=nope": "", "category=DONE": ""} {
		q, _ := url.ParseQuery(raw)
		f := board.ParseFilter(q)
		if f.Category != want {
			t.Errorf("%s: %q", raw, f.Category)
		}
		if want != "" && f.Query().Get("category") != want {
			t.Errorf("%s: query %v", raw, f.Query())
		}
	}
}

// TestFilterStatus: a status id is parsed, kept by With and Query, and
// cleared like any other key.
func TestFilterStatus(t *testing.T) {
	q, _ := url.ParseQuery("status=01ABC")
	f := board.ParseFilter(q)
	if f.Status != "01ABC" || f.Query().Get("status") != "01ABC" || !f.Active() {
		t.Fatalf("%+v %v", f, f.Query())
	}
	if g := f.With("tag", "ui"); g.Status != "01ABC" || g.Tag != "ui" {
		t.Fatalf("With dropped it: %+v", g)
	}
	if g := f.With("status", ""); g.Status != "" || g.Active() {
		t.Fatalf("not cleared: %+v", g)
	}
}

func TestFilterByAndSort(t *testing.T) {
	q, _ := url.ParseQuery("by=assignee&sort=priority&tag=ui")
	f := board.ParseFilter(q)
	if f.By != "assignee" || f.Sort != "priority" {
		t.Fatalf("parsed %+v", f)
	}
	if got := f.Query().Encode(); got != "by=assignee&sort=priority&tag=ui" {
		t.Errorf("query %q", got)
	}
	if g := f.With("tag", ""); g.By != "assignee" || g.Sort != "priority" || g.Tag != "" {
		t.Errorf("With dropped them: %+v", g)
	}
	if g := f.With("by", ""); g.By != "" || g.Sort != "priority" {
		t.Errorf("clearing by: %+v", g)
	}
	b := f.ForBoard()
	if b.By != "" || b.Sort != "" || b.Tag != "ui" {
		t.Errorf("ForBoard %+v", b)
	}
	for _, raw := range []string{"by=bogus&sort=bogus", "by=status&sort=board", "by=&sort="} {
		q, _ := url.ParseQuery(raw)
		if g := board.ParseFilter(q); g.By != "" || g.Sort != "" {
			t.Errorf("%s: %+v", raw, g)
		}
	}
}

func TestFilterProjects(t *testing.T) {
	q, _ := url.ParseQuery("project=B2&project=A1&project=B2&tag=ui&status=S1&milestone=M1")
	f := board.ParseFilter(q)
	if len(f.Projects) != 2 || f.Projects[0] != "B2" || f.Projects[1] != "A1" {
		t.Fatalf("repeated and deduplicated: %v", f.Projects)
	}
	// Query sorts them, so one set is one address.
	if got := f.Query().Encode(); got != "milestone=M1&project=A1&project=B2&status=S1&tag=ui" {
		t.Errorf("query %q", got)
	}
	// At most 50.
	raw := url.Values{}
	for i := range 60 {
		raw.Add("project", fmt.Sprintf("P%02d", i))
	}
	if n := len(board.ParseFilter(raw).Projects); n != 50 {
		t.Errorf("%d projects kept", n)
	}
	// Focus and the board drop them; they don't count as filtering.
	if b := f.ForBoard(); len(b.Projects) != 0 || b.Tag != "ui" {
		t.Errorf("ForBoard %+v", b)
	}
	if (board.Filter{Priority: -1, Projects: []string{"A1"}}).Active() {
		t.Error("projects alone is a filter")
	}
	// A spanning list drops the status filter and any milestone but none.
	s := f.ForSpanning()
	if s.Status != "" || s.Milestone != "" || s.Tag != "ui" || len(s.Projects) != 2 {
		t.Errorf("ForSpanning %+v", s)
	}
	if g := (board.Filter{Priority: -1, Milestone: "none"}).ForSpanning(); g.Milestone != "none" {
		t.Errorf("milestone none dropped: %+v", g)
	}
	// With sets and clears the list.
	if g := f.WithProjects([]string{"Z9"}); len(g.Projects) != 1 || g.Projects[0] != "Z9" || g.Tag != "ui" {
		t.Errorf("WithProjects %+v", g)
	}
	if g := f.WithProjects(nil); len(g.Projects) != 0 {
		t.Errorf("WithProjects(nil) %+v", g)
	}
}
