package signin

import (
	"database/sql"
	"reflect"
	"sync"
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

// tombstoneKeep is how long a destroyed token is remembered (VAQ-306), and
// tombstoneMax how many are: past it the oldest go first. A request that was
// in flight when its browser signed out finishes within seconds, far inside
// ten minutes.
const (
	tombstoneKeep = 10 * time.Minute
	tombstoneMax  = 10000
)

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
//
// Delete also remembers the token, in memory, for tombstoneKeep, and Commit
// refuses a remembered one (VAQ-306): scs marks every loaded session
// modified, so a request in flight while its browser signed out would
// otherwise write the row back and bring the sign-in with it.
type store struct {
	*sqlite3store.SQLite3Store
	r     *sql.DB
	codec scs.Codec
	now   func() time.Time

	// wmu orders a Delete (bury, then delete the row) against a Commit
	// (check the tombstone, then write), so a commit can't pass the check
	// and write after the sign-out's delete. mu guards tombs and is held
	// only briefly.
	wmu   sync.Mutex
	mu    sync.Mutex
	tombs map[string]time.Time // token to when it was destroyed
}

func newStore(r, w *sql.DB, codec scs.Codec, now func() time.Time) *store {
	return &store{
		SQLite3Store: sqlite3store.NewWithConfig(w, sqlite3store.Config{TableName: table, CleanUpInterval: 5 * time.Minute}),
		r:            r,
		codec:        codec,
		now:          now,
		tombs:        map[string]time.Time{},
	}
}

// Delete removes the session and remembers its token.
func (s *store) Delete(token string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.bury(token)
	return s.SQLite3Store.Delete(token)
}

func (s *store) bury(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.tombs) >= tombstoneMax {
		for t, at := range s.tombs {
			if now.Sub(at) >= tombstoneKeep {
				delete(s.tombs, t)
			}
		}
	}
	for len(s.tombs) >= tombstoneMax {
		oldest, first := "", true
		var at time.Time
		for t, a := range s.tombs {
			if first || a.Before(at) {
				oldest, at, first = t, a, false
			}
		}
		delete(s.tombs, oldest)
	}
	s.tombs[token] = now
}

func (s *store) buried(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.tombs[token]
	if ok && s.now().Sub(at) >= tombstoneKeep {
		delete(s.tombs, token)
		return false
	}
	return ok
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
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.buried(token) {
		return nil
	}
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
