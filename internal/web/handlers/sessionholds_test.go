package handlers

import "testing"

func TestHoldWords(t *testing.T) {
	for _, c := range []struct {
		claims []string
		doing  string
		n      int
		want   string
	}{
		{nil, "", -1, "coordinating, no claims"},
		{nil, "", 0, "coordinating, no claims"},
		{nil, "", 3, "no claims, 3 commits there in the last hour"},
		{[]string{"VAQ-1", "VAQ-2"}, "", -1, "holds VAQ-1, VAQ-2"},
		{[]string{"VAQ-1"}, "Gate\x1b[31m", 0, `holds VAQ-1; doing "Gate [31m"; no commits there in the last hour`},
		{nil, "Planning", 1, `doing "Planning"; 1 commit there in the last hour`},
	} {
		if got := holdWords(c.claims, c.doing, c.n); got != c.want {
			t.Errorf("holdWords(%v, %q, %d) = %q, want %q", c.claims, c.doing, c.n, got, c.want)
		}
	}
}
