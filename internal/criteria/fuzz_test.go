package criteria

import "testing"

func FuzzMark(f *testing.F) {
	for _, s := range []string{
		"## Acceptance criteria\n- a\n- b\n",
		"## Acceptance criteria\n- AC-1: a\n- AC-1: b\n- AC-0: c\n- AC-99999999999999999999: d\n",
		"## Acceptance criteria\r\n- [x] a\r\n  Given g\r\n  Then t\r\n",
		"```\n## Acceptance criteria\n- x\n```\n",
		"# Acceptance criteria\n1. a\n   - n\n2) b\n\n## Acceptance criteria\n* c\n",
		"- [ ]\n## Acceptance criteria\n- [ ]\n-\n- \n",
		"Acceptance criteria\n===\n- a\n",
		"> \t`", // panicked goldmark v1.8.2 (VAQ-333)
	} {
		f.Add(s, int64(1))
		f.Add(s, int64(-3))
	}
	f.Fuzz(func(t *testing.T, body string, next int64) {
		first := Mark(body, nil, next)
		seen := map[int64]bool{}
		for _, it := range first.Items {
			if it.Number < 1 || seen[it.Number] {
				t.Fatalf("bad or repeated number %d in %+v", it.Number, first.Items)
			}
			seen[it.Number] = true
		}
		second := Mark(first.Body, priors(first.Items), first.Next)
		if second.Body != first.Body || len(second.Added) != 0 {
			t.Fatalf("not idempotent:\n%q\n%q", first.Body, second.Body)
		}
		parsed := Parse(first.Body)
		if len(parsed) != len(first.Items) {
			t.Fatalf("Parse sees %d items, Mark returned %d", len(parsed), len(first.Items))
		}
	})
}
