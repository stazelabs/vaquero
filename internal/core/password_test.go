package core_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

const goodPassword = "correct horse battery"

func init() {
	ops = append(ops, coreOp{"SetPassword",
		func(c *core.Core, f fixture) error { return c.SetPassword(bg, f.Owner.ID, goodPassword) },
		func(c *core.Core, f fixture) error { return c.SetPassword(bg, f.Owner.ID, "short") }})
	// EndSignIns is exempt: it writes no event (AE-R4),
	// TestSetPasswordEndsSignIns.
}

func insertWebSession(t *testing.T, c *core.Core) {
	t.Helper()
	if _, err := c.DB.Exec(`INSERT INTO web_sessions (token, data, expiry) VALUES ('tok', x'00', 1e12)`); err != nil {
		t.Fatal(err)
	}
}

func webSessions(t *testing.T, c *core.Core) (n int) {
	t.Helper()
	if err := c.DB.QueryRow(`SELECT count(*) FROM web_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSetPasswordOwnerOnly(t *testing.T) {
	c, d, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	before := eventCount(t, d)
	for name, run := range map[string]func() error{
		"agent": func() error { return c.SetPassword(bg, claude.ID, goodPassword) },
		"mcp": func() error {
			return c.SetPassword(core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP}), f.Owner.ID, goodPassword)
		},
		"unknown": func() error { return c.SetPassword(bg, "no-such-actor", goodPassword) },
		"end":     func() error { return c.EndSignIns(bg, claude.ID) },
	} {
		err := run()
		var inv *core.Invalid
		if !errors.As(err, &inv) || inv.Fields["password"] != core.PasswordRule {
			t.Errorf("%s: %v, want the rule", name, err)
		}
	}
	if eventCount(t, d) != before {
		t.Fatal("a refusal wrote an event")
	}
	if set, _ := core.PasswordSet(bg, d.RQ); set {
		t.Fatal("a refused call set a password")
	}
	if err := c.SetPassword(bg, f.Owner.ID, goodPassword); err != nil {
		t.Fatal(err)
	}
	if set, err := core.PasswordSet(bg, d.RQ); err != nil || !set {
		t.Fatalf("PasswordSet %v, %v", set, err)
	}
}

func TestSetPasswordLength(t *testing.T) {
	c, _, f := newFixture(t)
	for pw, want := range map[string]string{
		"":                        "Use at least 12 characters.",
		"elevenchars":             "Use at least 12 characters.",
		"ñññññññññññ":             "Use at least 12 characters.",
		strings.Repeat("a", 1025): "Use at most 1024 characters.",
	} {
		err := c.SetPassword(bg, f.Owner.ID, pw)
		var inv *core.Invalid
		if !errors.As(err, &inv) || inv.Fields["password"] != want {
			t.Errorf("%d runes: %v, want %q", len([]rune(pw)), err, want)
		}
	}
	if err := c.SetPassword(bg, f.Owner.ID, "ñññññññññññ1"); err != nil {
		t.Fatalf("12 runes: %v", err)
	}
	if err := c.SetPassword(bg, f.Owner.ID, strings.Repeat("a", 1024)); err != nil {
		t.Fatalf("1024 runes: %v", err)
	}
	if err := c.SetPassword(bg, f.Owner.ID, "  twelve spaces"); err != nil {
		t.Fatalf("untrimmed: %v", err)
	}
}

func TestSetPasswordOneEvent(t *testing.T) {
	c, d, f := newFixture(t)
	before := eventCount(t, d)
	if err := c.SetPassword(bg, f.Owner.ID, goodPassword); err != nil {
		t.Fatal(err)
	}
	if eventCount(t, d) != before+1 {
		t.Fatal("not one event")
	}
	kind, actor, _, payload := newestEvent(t, c)
	hash, _ := hashOf(t, c)
	if kind != core.EvOwnerPasswordSet || actor != f.Owner.ID || payload != "{}" {
		t.Fatalf("event %s by %s: %s", kind, actor, payload)
	}
	var all string
	if err := c.DB.QueryRow(`SELECT group_concat(payload || ifnull(meta, ''), '|') FROM events`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(all, goodPassword) || strings.Contains(all, hash) {
		t.Fatal("an event holds the password or the hash")
	}
	if g, _ := core.KindGroupFor("access"); !slices.Contains(g.Kinds, core.EvOwnerPasswordSet) {
		t.Fatal("owner.password_set is not in Access")
	}
}

func TestCheckPassword(t *testing.T) {
	c, d, f := newFixture(t)
	if ok, _, err := core.CheckPassword(bg, d.RQ, goodPassword); ok || err != nil {
		t.Fatalf("unset: %v, %v", ok, err)
	}
	if err := c.SetPassword(bg, f.Owner.ID, goodPassword); err != nil {
		t.Fatal(err)
	}
	ok, after, err := core.CheckPassword(bg, d.RQ, goodPassword)
	if err != nil || !ok || after != timefmt.Format(c.Now()) {
		t.Fatalf("right: %v, %q, %v", ok, after, err)
	}
	if ok, _, _ := core.CheckPassword(bg, d.RQ, "wrong horse battery"); ok {
		t.Fatal("wrong accepted")
	}
	if ok, _, _ := core.CheckPassword(bg, d.RQ, ""); ok {
		t.Fatal("empty accepted")
	}
	h1, _ := hashOf(t, c)
	if err := c.SetPassword(bg, f.Owner.ID, goodPassword); err != nil {
		t.Fatal(err)
	}
	h2, _ := hashOf(t, c)
	if h1 == h2 {
		t.Fatal("the salt did not change")
	}
	const next = "another long passphrase"
	if err := c.SetPassword(bg, f.Owner.ID, next); err != nil {
		t.Fatal(err)
	}
	if ok, _, _ := core.CheckPassword(bg, d.RQ, goodPassword); ok {
		t.Fatal("old password still works")
	}
	if ok, _, _ := core.CheckPassword(bg, d.RQ, next); !ok {
		t.Fatal("new password refused")
	}
	var users int
	if err := c.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&users); err != nil || users != 1 {
		t.Fatalf("users %d, %v", users, err)
	}
}

func TestSetPasswordEndsSignIns(t *testing.T) {
	c, d, f := newFixture(t)
	insertWebSession(t, c)
	if err := c.SetPassword(bg, f.Owner.ID, goodPassword); err != nil {
		t.Fatal(err)
	}
	if webSessions(t, c) != 0 {
		t.Fatal("a signed-in browser survived SetPassword")
	}
	insertWebSession(t, c)
	before := eventCount(t, d)
	later := c.Now().Add(time.Minute)
	c.Now = func() time.Time { return later }
	if err := c.EndSignIns(bg, f.Owner.ID); err != nil {
		t.Fatal(err)
	}
	if webSessions(t, c) != 0 || eventCount(t, d) != before {
		t.Fatal("EndSignIns left browsers or wrote an event")
	}
	if _, after, _ := core.CheckPassword(bg, d.RQ, goodPassword); after != timefmt.Format(later) {
		t.Fatalf("sessions_valid_after %q", after)
	}
	// With no password set it still ends the browsers.
	c2, _, f2 := newFixture(t)
	insertWebSession(t, c2)
	if err := c2.EndSignIns(bg, f2.Owner.ID); err != nil || webSessions(t, c2) != 0 {
		t.Fatalf("no password: %v", err)
	}
}

var phc = regexp.MustCompile(`^\$argon2id\$v=19\$m=65536,t=1,p=4\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`)

func TestHashFormat(t *testing.T) {
	c, _, f := newFixture(t)
	if err := c.SetPassword(bg, f.Owner.ID, goodPassword); err != nil {
		t.Fatal(err)
	}
	if h, _ := hashOf(t, c); !phc.MatchString(h) {
		t.Fatalf("hash %q", h)
	}
}

func hashOf(t *testing.T, c *core.Core) (hash, at string) {
	t.Helper()
	if err := c.DB.QueryRow(`SELECT password_hash, password_set_at FROM users`).Scan(&hash, &at); err != nil {
		t.Fatal(err)
	}
	return hash, at
}
