package archive_test

import "testing"

// VAQ-137: runs and their tickets are exported after tickets and load
// back, the removed run gone, and the decisions naming run-1 still name it.
func TestRunsRoundTrip(t *testing.T) {
	d, store := seeded(t)
	b := export(t, d, store)
	tbl := tables(t, unpack(t, b)[0].data)
	if n, m := len(tbl["runs"]), len(tbl["run_tickets"]); n != 1 || m != 2 {
		t.Fatalf("exported %d runs and %d run tickets, want 1 and 2", n, m)
	}
	if _, ok := tbl["release_runs"]; !ok {
		t.Fatal("release_runs not exported")
	}
	db, err := load(t, b)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.R.QueryRow(`SELECT count(*) FROM run_tickets rt JOIN runs r ON r.id = rt.run_id
		WHERE r.name = 'run-1' AND r.branch = 'run-1' AND r.merged_head = ''`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d run tickets loaded, %v", n, err)
	}
	if err := db.R.QueryRow(`SELECT count(*) FROM decisions WHERE run_id = 'run-1'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d decisions naming run-1, %v", n, err)
	}
}
