package handlers

import (
	"testing"
	"time"
)

// AC-R5: days since is whole 24-hour spans, never below 0.
func TestAuditDaysSince(t *testing.T) {
	at := time.Date(2026, 11, 18, 23, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		now  time.Time
		want int
	}{
		{at.Add(-time.Hour), 0},
		{time.Date(2026, 11, 19, 0, 1, 0, 0, time.UTC), 0},
		{time.Date(2026, 11, 19, 22, 59, 0, 0, time.UTC), 0},
		{time.Date(2026, 11, 19, 23, 0, 0, 0, time.UTC), 1},
		{time.Date(2026, 11, 20, 23, 0, 0, 0, time.UTC), 2},
	} {
		if got := auditDaysSince(c.now, at); got != c.want {
			t.Errorf("%v: %d, want %d", c.now, got, c.want)
		}
	}
}
