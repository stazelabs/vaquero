package signin

import (
	"database/sql"
	"reflect"
	"time"

	"github.com/alexedwards/scs/sqlite3store"
	"github.com/alexedwards/scs/v2"
)

// table is the sign-in table (migration 0024).
const table = "web_sessions"

// slideThrottle is how stale a stored session expiry may get before an
// otherwise unchanged session is written back. scs marks every loaded
// session modified when IdleTimeout is set, so without this every signed-in
// request would REPLACE its row on the single writer connection.
const slideThrottle = time.Hour

// store reads sessions on the reader pool and writes them on the writer.
// Find and All use the reader; Commit and Delete (and the expired-row
// cleanup goroutine, started once by the embedded store) use the writer.
//
// Commit skips the write when the session's decoded data (values and
// absolute deadline) equal the stored row's and the new expiry is (about) 0 to
// slideThrottle later than the stored one. The idle timeout therefore slides
// at most once an hour: a session can idle out up to slideThrottle earlier
// than IdleTimeout after its last request, never later, and the absolute
// Lifetime is untouched. Any change to the data still commits at once, and
// sign-out's Destroy goes to Delete.
type store struct {
	*sqlite3store.SQLite3Store
	r     *sql.DB
	codec scs.Codec
}

func newStore(r, w *sql.DB, codec scs.Codec) *store {
	return &store{
		SQLite3Store: sqlite3store.NewWithConfig(w, sqlite3store.Config{TableName: table, CleanUpInterval: 5 * time.Minute}),
		r:            r,
		codec:        codec,
	}
}

// Find reads the live (unexpired) session on the reader.
func (s *store) Find(token string) ([]byte, bool, error) {
	var b []byte
	err := s.r.QueryRow(`SELECT data FROM `+table+` WHERE token = ? AND julianday('now') < expiry`, token).Scan(&b)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

// All lists the live sessions on the reader (scs.IterableStore).
func (s *store) All() (map[string][]byte, error) {
	rows, err := s.r.Query(`SELECT token, data FROM ` + table + ` WHERE julianday('now') < expiry`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var (
			tok string
			b   []byte
		)
		if err := rows.Scan(&tok, &b); err != nil {
			return nil, err
		}
		out[tok] = b
	}
	return out, rows.Err()
}

// Commit writes the session on the writer unless the throttle says the
// stored row already says the same thing.
func (s *store) Commit(token string, b []byte, expiry time.Time) error {
	if s.unchanged(token, b, expiry) {
		return nil
	}
	return s.SQLite3Store.Commit(token, b, expiry)
}

func (s *store) unchanged(token string, b []byte, expiry time.Time) bool {
	var (
		old  []byte
		unix float64
	)
	err := s.r.QueryRow(`SELECT data, (expiry - 2440587.5) * 86400.0 FROM `+table+` WHERE token = ?`, token).Scan(&old, &unix)
	if err != nil {
		return false // no row, or unreadable: write
	}
	stored := time.Unix(0, int64(unix*1e9))
	// The stored expiry is a julian day float, good to about a
	// millisecond, so a request just after the last one can read a hair
	// early: allow a second of that.
	if d := expiry.Sub(stored); d < -time.Second || d > slideThrottle {
		return false
	}
	dl, vals, err := s.codec.Decode(b)
	if err != nil {
		return false
	}
	odl, ovals, err := s.codec.Decode(old)
	if err != nil {
		return false
	}
	return dl.Equal(odl) && reflect.DeepEqual(vals, ovals)
}
