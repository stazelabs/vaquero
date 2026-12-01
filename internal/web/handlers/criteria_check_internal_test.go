package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

func TestHasIdentifier(t *testing.T) {
	for _, c := range []struct {
		text, name string
		want       bool
	}{
		{"func TestA(t *testing.T) {}", "TestA", true},
		{"func TestAB(t *testing.T) {}", "TestA", false},
		{"func TestAB(t) {}\nfunc TestA(t) {}", "TestA", true},
		{"def test_a_b(): pass", "test_a", false},
		{"it('TestA', () => {})", "TestA", true},
		{"ends with TestA", "TestA", true},
		{"TestA2", "TestA", false},
		{"TestAé", "TestA", false},
		{"anything", "", false},
	} {
		if got := hasIdentifier(c.text, c.name); got != c.want {
			t.Errorf("%q in %q: %v", c.name, c.text, got)
		}
	}
}

// failingDB fails the read named fail.
type failingDB struct {
	gen.DBTX
	fail string
}

func (f failingDB) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if strings.HasPrefix(q, "-- name: "+f.fail+" ") {
		return nil, errors.New("disk on fire")
	}
	return f.DBTX.QueryContext(ctx, q, args...)
}

// A read that fails is an error, never evidence quietly left unchecked.
func TestCheckAllReportsAFailedRead(t *testing.T) {
	db := dbtest.New(t)
	d := Deps{R: gen.New(failingDB{DBTX: db.R, fail: "ListDecisionsByIDs"}), Logger: slog.New(slog.DiscardHandler)}
	cs := []api.Criterion{{Number: 1, Evidence: []api.EvidenceItem{{Kind: "note", Target: "x"}, {Kind: "review", Target: "01M8SB9DRPQP7X9HRV5K1ZF5CE"}}}}
	ok, err := checkAll(context.Background(), d, gen.Project{Key: "VAQ"}, cs, true)
	if err == nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
	if cs[0].Evidence[0].Checked || cs[0].Evidence[0].Check != "" {
		t.Fatalf("filled on failure: %+v", cs[0].Evidence)
	}
}
