package archive_test

import "testing"

// VAQ-182: the work log is exported after comments and loads back.
func TestWorkLogRoundTrips(t *testing.T) {
	d, store := seeded(t)
	b := export(t, d, store)
	if rows := tables(t, unpack(t, b)[0].data)["work_log"]; len(rows) != 2 {
		t.Fatalf("exported %d work log entries, want 2", len(rows))
	}
	db, err := load(t, b)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.R.QueryRow("SELECT count(*) FROM work_log WHERE body IN ('Read the **board** code.', 'Sorted the lasso first.')").Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d entries loaded, %v", n, err)
	}
}
