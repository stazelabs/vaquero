package web

import (
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/middleware"
)

// NeedPassword is what a hosted server with no password says: in its log,
// its refusals and the command line's error.
const NeedPassword = "Hosted mode needs a password: run `vaquero password` first."

// Waiting is hosted mode's handler while no password is set (VAQ-296). It
// answers /healthz and PUT /api/v1/me/password (the local token only, as
// ever) and every other request with 503 and NeedPassword as plain text: no
// page, no sign-in page, no session cookie, no MCP, no other API route, so
// nothing is reachable without a password to sign in with. When the password
// route answers 204 it switches, without a restart, to NewRouter's normal
// hosted router; a request in flight finishes on the handler it began on.
type Waiting struct {
	d    handlers.Deps
	cur  atomic.Pointer[http.Handler]
	once sync.Once
	// Ready is closed when the switch has happened.
	Ready chan struct{}
}

// NewWaiting builds the waiting handler for a hosted d (it needs the same
// Deps as NewRouter, which it builds on the switch).
func NewWaiting(d handlers.Deps) *Waiting {
	w := &Waiting{d: d, Ready: make(chan struct{})}
	h := w.waitingRouter()
	w.cur.Store(&h)
	return w
}

func (w *Waiting) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	(*w.cur.Load()).ServeHTTP(rw, r)
}

func (w *Waiting) waitingRouter() http.Handler {
	d := w.d
	unavailable := func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-store")
		rw.WriteHeader(http.StatusServiceUnavailable)
		_, _ = rw.Write([]byte(NeedPassword))
	}
	auth := middleware.APIToken(middleware.APIAuth{R: d.R, Touch: d.Touch, Now: d.Now, Logger: d.Logger,
		OneUser: true, OwnerID: d.Actor.ID, Agent: d.Core.EnsureAgent})
	r := chi.NewRouter()
	r.Use(
		middleware.RequestID,
		middleware.Recover(d.Logger),
		middleware.HostCheck(d.Cfg.AllowedHosts(), d.Cfg.PublicHost(), d.Logger),
		middleware.Logger(d.Logger),
		middleware.SecurityHeaders(hsts(d)),
		// The same limit and provenance as the normal router, so the
		// password event records its surface and client.
		middleware.BodyLimit(middleware.MaxBody, nil),
		middleware.Origin,
		chimw.GetHead,
	)
	r.NotFound(unavailable)
	r.MethodNotAllowed(unavailable)
	r.Get("/healthz", handlers.Healthz(d))
	r.With(middleware.APIHeaders, auth).Put("/api/v1/me/password", func(rw http.ResponseWriter, req *http.Request) {
		sw := &statusWriter{ResponseWriter: rw}
		handlers.APIPasswordSet(d)(sw, req)
		if sw.status == http.StatusNoContent {
			w.switchOver()
		}
	})
	return r
}

// switchOver makes the normal router current, once: two password requests
// that both answer 204 build one router and close Ready once.
func (w *Waiting) switchOver() {
	w.once.Do(func() {
		h := NewRouter(w.d)
		w.cur.Store(&h)
		close(w.Ready)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}
