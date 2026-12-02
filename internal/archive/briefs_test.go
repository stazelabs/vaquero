package archive_test

import (
	"database/sql"
	"strings"
	"testing"
)

// TestExportImportKeepsBriefs (VAQ-344): the seeded brief and both its
// revisions survive an export and an import unchanged.
func TestExportImportKeepsBriefs(t *testing.T) {
	d, store := seeded(t)
	const q = `SELECT b.id, b.project_id, b.revision, b.body, b.created_at, b.updated_at, b.updated_by,
		group_concat(r.revision || ':' || r.body || ':' || r.at || ':' || r.actor_id, '|')
		FROM briefs b JOIN brief_revisions r ON r.brief_id = b.id GROUP BY b.id ORDER BY b.id`
	scan := func(db *sql.DB) [8]string {
		t.Helper()
		var out [8]string
		ptrs := make([]any, len(out))
		for i := range out {
			ptrs[i] = &out[i]
		}
		if err := db.QueryRow(q).Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := scan(d.R)
	if want[2] != "2" {
		t.Fatalf("the seed has no brief with two revisions: %v", want)
	}
	loaded, err := load(t, export(t, d, store))
	if err != nil {
		t.Fatal(err)
	}
	if got := scan(loaded.R); got != want {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

// TestExportImportKeepsDecisionBasis (VAQ-345): the seed's assumptions and
// found ruling keep their basis and source through an export and an
// import.
func TestExportImportKeepsDecisionBasis(t *testing.T) {
	d, store := seeded(t)
	const q = `SELECT group_concat(id || ':' || basis || ':' || source || ':' || state, '|')
		FROM (SELECT * FROM decisions WHERE basis <> '' ORDER BY id)`
	scan := func(db *sql.DB) string {
		t.Helper()
		var s string
		if err := db.QueryRow(q).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := scan(d.R)
	if !strings.Contains(want, ":found:LICENSE:") || !strings.Contains(want, ":assumed:brief rev 2:") {
		t.Fatalf("the seed has no found ruling or assumption with a source: %s", want)
	}
	loaded, err := load(t, export(t, d, store))
	if err != nil {
		t.Fatal(err)
	}
	if got := scan(loaded.R); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
