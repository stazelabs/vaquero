package board_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
)

func TestFirstLineStripsMarkdown(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"## Done", "Done"},
		{"- item", "item"},
		{"* item", "item"},
		{"+ item", "item"},
		{"1. step", "step"},
		{"2) step", "step"},
		{"- [x] step", "step"},
		{"- [ ] step", "step"},
		{"- [X] step", "step"},
		{"**done**", "done"},
		{"__done__", "done"},
		{"*soft* word", "soft word"},
		{"_soft_ word", "soft word"},
		{"~~old~~ new", "old new"},
		{"`code`", "code"},
		{"[text](https://x.example)", "text"},
		{"![alt](a.png)", "alt"},
		{"> quote", "quote"},
		{"> ## quoted heading", "quoted heading"},
		{"**done** the step", "done the step"},
		{"_a_ _b_", "a b"},
		// Keepers.
		{"snake_case_name", "snake_case_name"},
		{"foo__bar__baz", "foo__bar__baz"},
		{"call __init__ now", "call init now"},
		{"__a__ __b__", "a b"},
		{"2*3*4", "2*3*4"},
		{"a - b", "a - b"},
		{"plain text", "plain text"},
		// Skipped lines.
		{"```go\ncode\n```", "code"},
		{"---\nfirst words", "first words"},
		{"***\n___\nafter rules", "after rules"},
		{"## \nnext line", "next line"},
		{"\n\n  \n", ""},
	} {
		if got := board.FirstLine(tc.in, 100); got != tc.want {
			t.Errorf("FirstLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// The cut comes after the markup is gone.
	if got := board.FirstLine("**abcdefghij**", 4); got != "abcd" {
		t.Errorf("clip after stripping: %q", got)
	}
	if got := board.FirstLine(strings.Repeat("x", 20), 5); len([]rune(got)) > 5 {
		t.Errorf("not clipped: %q", got)
	}
}
