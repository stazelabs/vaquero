package signin

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/stazelabs/vaquero/internal/config"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

const (
	keyActor    = "actor_id"
	keySignedIn = "signed_in_at"
	keySide     = "side"

	sidePublic   = "public"
	sideLoopback = "loopback"

	lifetime = 90 * 24 * time.Hour
	idle     = 30 * 24 * time.Hour

	// SecureCookie is the cookie's name on the public https Host.
	SecureCookie = "__Host-vq_signin"
	// LoopbackCookie is the cookie's name on a loopback Host (AE-R1).
	LoopbackCookie = "vq_signin"
)

// Manager is the two session managers over one store. See the package
// comment for the cookies.
type Manager struct {
	cfg      config.Config
	now      func() time.Time
	store    *store
	secure   *scs.SessionManager
	loopback *scs.SessionManager
}

// New builds the managers: reads on r, writes on w. now stamps signed_in_at.
func New(r, w *sql.DB, cfg config.Config, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	m := &Manager{cfg: cfg, now: now}
	m.loopback = newScs(LoopbackCookie, false)
	m.store = newStore(r, w, m.loopback.Codec, now)
	m.loopback.Store = m.store
	m.secure = newScs(SecureCookie, true)
	m.secure.Store = m.store
	return m
}

func newScs(name string, secure bool) *scs.SessionManager {
	sm := scs.New()
	sm.Lifetime = lifetime
	sm.IdleTimeout = idle
	sm.Cookie.Name = name
	sm.Cookie.HttpOnly = true
	sm.Cookie.SameSite = http.SameSiteLaxMode
	sm.Cookie.Secure = secure
	sm.Cookie.Path = "/"
	return sm
}

// SetErrorFunc sets what both managers do when the store fails while a
// request loads or saves its session (scs's ErrorFunc). Without it scs
// answers a plain 500 and logs through the standard log package.
func (m *Manager) SetErrorFunc(f func(http.ResponseWriter, *http.Request, error)) {
	m.secure.ErrorFunc = f
	m.loopback.ErrorFunc = f
}

// Close stops the expired-row cleanup.
func (m *Manager) Close() { m.store.StopCleanup() }

// hostOf is a request's Host without its port, lowercased.
func hostOf(r *http.Request) string {
	h := r.Host
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.HasSuffix(h, "]") {
		h = h[:i]
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

// Secure reports whether r is on the public https Host.
func (m *Manager) Secure(r *http.Request) bool {
	return m.cfg.PublicHTTPS() && hostOf(r) == m.cfg.PublicHost()
}

// side names which cookie r's Host uses. A session records the side that
// signed it in and is refused on the other, so a token set on a loopback
// Host (plain http, visible to any local server) never signs in on the
// public one.
func (m *Manager) side(r *http.Request) string {
	if m.Secure(r) {
		return sidePublic
	}
	return sideLoopback
}

// pick is the manager for r's Host. HostCheck refuses any other Host, so one
// that is not the public https one is treated as loopback.
func (m *Manager) pick(r *http.Request) *scs.SessionManager {
	if m.Secure(r) {
		return m.secure
	}
	return m.loopback
}

// LoadAndSave loads the request's session with the manager its Host picks
// and saves it after next.
func (m *Manager) LoadAndSave(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.pick(r).LoadAndSave(next).ServeHTTP(w, r)
	})
}

// SignIn signs r's session in as actorID: the token is renewed, so one set
// before sign-in is dead, and signed_in_at is recorded.
func (m *Manager) SignIn(_ http.ResponseWriter, r *http.Request, actorID string) error {
	sm := m.pick(r)
	ctx := r.Context()
	if err := sm.RenewToken(ctx); err != nil {
		return err
	}
	sm.Put(ctx, keyActor, actorID)
	sm.Put(ctx, keySide, m.side(r))
	sm.Put(ctx, keySignedIn, timefmt.Format(m.now()))
	return nil
}

// SignOut destroys r's session.
func (m *Manager) SignOut(r *http.Request) error {
	return m.pick(r).Destroy(r.Context())
}

// SignedIn reports whether r's session is signed in and began after
// validAfter (users.sessions_valid_after, "" when none). timefmt instants
// are fixed-width UTC and sort lexically, so they compare as strings; a
// session with no recorded instant is refused once validAfter is set.
func (m *Manager) SignedIn(r *http.Request, validAfter string) bool {
	sm := m.pick(r)
	ctx := r.Context()
	if sm.GetString(ctx, keyActor) == "" || sm.GetString(ctx, keySide) != m.side(r) {
		return false
	}
	at := sm.GetString(ctx, keySignedIn)
	if validAfter == "" {
		return true
	}
	return at != "" && at > validAfter
}

// Current is SignedIn judged on the store as it is now, not on the session
// the request loaded when it began: a long-lived request (the live stream)
// asks it again to learn that its browser signed out since (VAQ-307).
func (m *Manager) Current(r *http.Request, validAfter string) bool {
	sm := m.pick(r)
	c, err := r.Cookie(sm.Cookie.Name)
	if err != nil || c.Value == "" {
		return false
	}
	ctx, err := sm.Load(context.Background(), c.Value)
	if err != nil {
		return false
	}
	if sm.GetString(ctx, keyActor) == "" || sm.GetString(ctx, keySide) != m.side(r) {
		return false
	}
	return validAfter == "" || (sm.GetString(ctx, keySignedIn) != "" && sm.GetString(ctx, keySignedIn) > validAfter)
}

// ActorID is the signed-in actor's id, or "".
func (m *Manager) ActorID(r *http.Request) string {
	sm := m.pick(r)
	if sm.GetString(r.Context(), keySide) != m.side(r) {
		return ""
	}
	return sm.GetString(r.Context(), keyActor)
}

// peer is the address of the other end of the connection.
func peer(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}
