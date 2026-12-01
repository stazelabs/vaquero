package handlers

import "testing"

func TestGitGateBoundsBatches(t *testing.T) {
	g := NewGitGate(MaxGitBatches)
	var releases []func()
	for i := range MaxGitBatches {
		r, ok := g.try()
		if !ok {
			t.Fatalf("batch %d refused with %d slots", i+1, MaxGitBatches)
		}
		releases = append(releases, r)
	}
	if _, ok := g.try(); ok {
		t.Fatal("a fifth batch ran at once")
	}
	releases[0]()
	r, ok := g.try()
	if !ok {
		t.Fatal("a freed slot wasn't reusable")
	}
	r()
	if r, ok := (*GitGate)(nil).try(); !ok {
		t.Fatal("a nil gate refused")
	} else {
		r()
	}
}
