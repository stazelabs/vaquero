package archive_test

import (
	"database/sql"
	"slices"
	"testing"
)

// TestExportImportViews: the seeded saved view (VAQ-178), renamed once,
// survives an export and an import whole, and the deleted one stays gone.
func TestExportImportViews(t *testing.T) {
	d, store := seeded(t)
	const q = `SELECT v.id, a.name, v.name, v.query, v.created_at, v.updated_at FROM views v
		JOIN actors a ON a.id = v.actor_id ORDER BY v.id`
	scan := func(db *sql.DB) [][6]string {
		t.Helper()
		rows, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out [][6]string
		for rows.Next() {
			var r [6]string
			if err := rows.Scan(&r[0], &r[1], &r[2], &r[3], &r[4], &r[5]); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}
	want := scan(d.R)
	if len(want) != 1 || want[0][2] != "Open bugs" || want[0][3] == "" {
		t.Fatalf("the seed needs one view, Open bugs: %v", want)
	}
	loaded, err := load(t, export(t, d, store))
	if err != nil {
		t.Fatal(err)
	}
	if got := scan(loaded.R); !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
