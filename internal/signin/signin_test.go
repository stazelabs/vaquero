package signin

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/stazelabs/vaquero/internal/config"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

func hostedCfg(t *testing.T, raw string) config.Config {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return config.Config{PublicURL: u}
}

func newManager(t *testing.T, cfg config.Config, now func() time.Time) (*Manager, dbtest.DB) {
	t.Helper()
	db := dbtest.New(t)
	m := New(db.R, db.W, cfg, now)
	t.Cleanup(m.Close)
	return m, db
}

// do runs fn in one request on host through m, sending cookies, and returns
// the cookies the response set.
func do(t *testing.T, m *Manager, host string, cookies []*http.Cookie, fn func(r *http.Request)) []*http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	m.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fn(r) })).ServeHTTP(rec, req)
	return rec.Result().Cookies()
}

func TestCookieByHost(t *testing.T) {
	m, _ := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	signIn := func(host string) []*http.Cookie {
		return do(t, m, host, nil, func(r *http.Request) {
			if err := m.SignIn(nil, r, "a1"); err != nil {
				t.Fatal(err)
			}
		})
	}
	pub := signIn("vq.example.com")
	if len(pub) != 1 || pub[0].Name != "__Host-vq_signin" || !pub[0].Secure || !pub[0].HttpOnly || pub[0].SameSite != http.SameSiteLaxMode || pub[0].Path != "/" || pub[0].Domain != "" {
		t.Fatalf("public cookie = %+v", pub)
	}
	loop := signIn("127.0.0.1:7999")
	if len(loop) != 1 || loop[0].Name != "vq_signin" || loop[0].Secure || !loop[0].HttpOnly {
		t.Fatalf("loopback cookie = %+v", loop)
	}
	// The public cookie is not accepted on loopback, nor the loopback one on the public host.
	do(t, m, "127.0.0.1:7999", pub, func(r *http.Request) {
		if m.SignedIn(r, "") {
			t.Error("public cookie accepted on loopback")
		}
	})
	do(t, m, "vq.example.com", loop, func(r *http.Request) {
		if m.SignedIn(r, "") {
			t.Error("loopback cookie accepted on the public host")
		}
	})
	do(t, m, "vq.example.com", pub, func(r *http.Request) {
		if !m.SignedIn(r, "") || m.ActorID(r) != "a1" {
			t.Error("public cookie not accepted on the public host")
		}
	})
	do(t, m, "[::1]:7999", loop, func(r *http.Request) {
		if !m.SignedIn(r, "") {
			t.Error("loopback cookie not accepted on [::1]")
		}
	})
}

func TestHTTPPublicURLUsesLoopbackCookie(t *testing.T) {
	m, _ := newManager(t, hostedCfg(t, "http://localhost:7999"), nil)
	cs := do(t, m, "localhost:7999", nil, func(r *http.Request) {
		if m.Secure(r) {
			t.Error("http public URL is Secure")
		}
		_ = m.SignIn(nil, r, "a1")
	})
	if len(cs) != 1 || cs[0].Name != "vq_signin" || cs[0].Secure {
		t.Fatalf("cookie = %+v", cs)
	}
}

func TestSignInRenewsToken(t *testing.T) {
	m, _ := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	// A session exists before sign-in (as /signin's GET would make it).
	before := do(t, m, "vq.example.com", nil, func(r *http.Request) {
		m.pick(r).Put(r.Context(), "next", "/x")
	})
	if len(before) != 1 {
		t.Fatalf("before = %+v", before)
	}
	after := do(t, m, "vq.example.com", before, func(r *http.Request) {
		if err := m.SignIn(nil, r, "a1"); err != nil {
			t.Fatal(err)
		}
	})
	if len(after) != 1 || after[0].Value == before[0].Value {
		t.Fatalf("token not renewed: %v -> %v", before, after)
	}
	do(t, m, "vq.example.com", before, func(r *http.Request) {
		if m.SignedIn(r, "") {
			t.Error("the old token is signed in")
		}
	})
}

func TestSignedInAfterPasswordChange(t *testing.T) {
	at := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	m, _ := newManager(t, hostedCfg(t, "https://vq.example.com"), func() time.Time { return at })
	cs := do(t, m, "vq.example.com", nil, func(r *http.Request) { _ = m.SignIn(nil, r, "a1") })
	check := func(validAfter string, want bool) {
		t.Helper()
		do(t, m, "vq.example.com", cs, func(r *http.Request) {
			if got := m.SignedIn(r, validAfter); got != want {
				t.Errorf("SignedIn(%q) = %v, want %v", validAfter, got, want)
			}
		})
	}
	check("", true)
	check(timefmt.Format(at.Add(-time.Second)), true)
	check(timefmt.Format(at), false)
	check(timefmt.Format(at.Add(time.Minute)), false)
}

func TestSignedInNeedsActor(t *testing.T) {
	m, _ := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	cs := do(t, m, "vq.example.com", nil, func(r *http.Request) {
		m.pick(r).Put(r.Context(), keySignedIn, timefmt.Format(time.Now()))
	})
	do(t, m, "vq.example.com", cs, func(r *http.Request) {
		if m.SignedIn(r, "") {
			t.Error("signed in without an actor")
		}
	})
}

func TestSignOut(t *testing.T) {
	m, db := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	cs := do(t, m, "vq.example.com", nil, func(r *http.Request) { _ = m.SignIn(nil, r, "a1") })
	do(t, m, "vq.example.com", cs, func(r *http.Request) {
		if err := m.SignOut(r); err != nil {
			t.Error(err)
		}
	})
	var n int
	if err := db.W.QueryRow(`SELECT COUNT(*) FROM web_sessions`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows = %d, %v", n, err)
	}
	do(t, m, "vq.example.com", cs, func(r *http.Request) {
		if m.SignedIn(r, "") {
			t.Error("signed in after sign-out")
		}
	})
}

func writeCounter(t *testing.T, db *sql.DB) func() int {
	t.Helper()
	// A real table: the writer and reader are different connections.
	for _, q := range []string{
		`CREATE TABLE sess_log (n INTEGER)`,
		`CREATE TRIGGER sess_log_ins AFTER INSERT ON web_sessions BEGIN INSERT INTO sess_log VALUES (1); END`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return func() int {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sess_log`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
}

func storedExpiry(t *testing.T, db *sql.DB) time.Time {
	t.Helper()
	var unix float64
	if err := db.QueryRow(`SELECT (expiry - 2440587.5) * 86400.0 FROM web_sessions`).Scan(&unix); err != nil {
		t.Fatal(err)
	}
	return time.Unix(0, int64(unix*1e9))
}

func setExpiry(t *testing.T, db *sql.DB, to time.Time) {
	t.Helper()
	if _, err := db.Exec(`UPDATE web_sessions SET expiry = julianday(?)`, to.UTC().Format("2006-01-02T15:04:05.999")); err != nil {
		t.Fatal(err)
	}
}

func TestStoreSlideThrottle(t *testing.T) {
	m, db := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	const host = "vq.example.com"
	cs := do(t, m, host, nil, func(r *http.Request) {
		_ = m.SignIn(nil, r, "a1")
		m.pick(r).Put(r.Context(), "k", "v1")
	})
	writes := writeCounter(t, db.W)
	read := func(fn func(r *http.Request)) {
		do(t, m, host, cs, fn)
	}

	read(func(r *http.Request) {
		if !m.SignedIn(r, "") {
			t.Error("session not read")
		}
	})
	if n := writes(); n != 0 {
		t.Fatalf("unchanged request wrote %d times", n)
	}

	fresh := storedExpiry(t, db.W)
	setExpiry(t, db.W, fresh.Add(-30*time.Minute))
	read(func(*http.Request) {})
	if n := writes(); n != 0 {
		t.Fatalf("30 minutes stale wrote %d times", n)
	}
	setExpiry(t, db.W, fresh.Add(-2*time.Hour))
	read(func(*http.Request) {})
	if n := writes(); n != 1 {
		t.Fatalf("2 hours stale wrote %d times, want 1", n)
	}
	if d := time.Since(storedExpiry(t, db.W).Add(-idle)); d < -time.Minute || d > time.Minute {
		t.Errorf("expiry did not slide to now+30d: off by %v", d)
	}

	read(func(r *http.Request) { m.pick(r).Put(r.Context(), "k", "v2") })
	if n := writes(); n != 2 {
		t.Fatalf("changed value wrote %d times total, want 2", n)
	}

	setExpiry(t, db.W, time.Now().Add(-time.Minute))
	read(func(r *http.Request) {
		if m.SignedIn(r, "") {
			t.Error("expired session still signed in")
		}
	})
}

func TestCookieSideBound(t *testing.T) {
	m, _ := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	const pubHost, loopHost = "vq.example.com", "127.0.0.1:7999"
	signIn := func(host string) *http.Cookie {
		cs := do(t, m, host, nil, func(r *http.Request) { _ = m.SignIn(nil, r, "a1") })
		return cs[0]
	}
	pub, loop := signIn(pubHost), signIn(loopHost)
	replay := func(c *http.Cookie, name, host string) {
		t.Helper()
		do(t, m, host, []*http.Cookie{{Name: name, Value: c.Value}}, func(r *http.Request) {
			if m.SignedIn(r, "") || m.ActorID(r) != "" {
				t.Errorf("%s token signed in as %s on %s", c.Name, name, host)
			}
		})
	}
	replay(loop, "__Host-vq_signin", pubHost)
	replay(pub, "vq_signin", loopHost)
	// Each still works on its own side.
	do(t, m, pubHost, []*http.Cookie{pub}, func(r *http.Request) {
		if !m.SignedIn(r, "") || m.ActorID(r) != "a1" {
			t.Error("public sign-in lost")
		}
	})
	do(t, m, loopHost, []*http.Cookie{loop}, func(r *http.Request) {
		if !m.SignedIn(r, "") {
			t.Error("loopback sign-in lost")
		}
	})
}

func TestSessionTimes(t *testing.T) {
	m, _ := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	for _, sm := range []*scs.SessionManager{m.secure, m.loopback} {
		if sm.Lifetime != 90*24*time.Hour || sm.IdleTimeout != 30*24*time.Hour {
			t.Errorf("lifetime %v idle %v", sm.Lifetime, sm.IdleTimeout)
		}
	}
}

// VAQ-306: a request in flight while its browser signs out does not write
// its session back.
func TestSignOutDuringRequestStaysOut(t *testing.T) {
	m, db := newManager(t, hostedCfg(t, "https://vq.example.com"), nil)
	const host = "vq.example.com"
	cs := do(t, m, host, nil, func(r *http.Request) { _ = m.SignIn(nil, r, "a1") })
	do(t, m, host, cs, func(r *http.Request) {
		if !m.SignedIn(r, "") {
			t.Error("not signed in")
		}
		// The sign out lands while this request is still running.
		do(t, m, host, cs, func(r *http.Request) {
			if err := m.SignOut(r); err != nil {
				t.Error(err)
			}
		})
		m.pick(r).Put(r.Context(), "k", "changed") // so its save writes
	})
	var n int
	if err := db.W.QueryRow(`SELECT COUNT(*) FROM web_sessions`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows = %d, %v", n, err)
	}
	do(t, m, host, cs, func(r *http.Request) {
		if m.SignedIn(r, "") {
			t.Error("signed in again after the in-flight save")
		}
	})
}

func TestTombstonesAreBounded(t *testing.T) {
	now := time.Unix(1000, 0)
	m, _ := newManager(t, hostedCfg(t, "https://vq.example.com"), func() time.Time { return now })
	for i := range tombstoneMax + 50 {
		m.store.bury("t" + string(rune('a'+i%26)) + time.Duration(i).String())
	}
	if n := len(m.store.tombs); n > tombstoneMax {
		t.Fatalf("%d tombstones", n)
	}
	m.store.bury("old")
	now = now.Add(tombstoneKeep + time.Second)
	if m.store.buried("old") {
		t.Fatal("tombstone outlived its time")
	}
}
