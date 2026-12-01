package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/signin"
	"github.com/stazelabs/vaquero/internal/web/flash"
	"github.com/stazelabs/vaquero/internal/web/middleware"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// Hosted mode's sign-in (VAQ-267). The router mounts these, and SignInState
// with middleware.RequireSignIn, only when Deps.SignIn is set; local mode
// has no sign-in page, no gate and no cookie. Sign-ins, refusals and
// sign-outs go to the request log with the client address, never the
// password or a token; they are not events.

const (
	msgWrongPassword = "That password isn't right."
	msgTooManyTries  = "Too many tries. Wait a minute and try again."
)

// SignInState gives a hosted-mode request its sign-in state
// (templates.WithSignIn), read on first use: the browser's session must be
// the owner's, on its own side, and signed in after the owner's
// sessions_valid_after (one read through Deps.R). With no password row,
// nobody is signed in. It runs after Manager.LoadAndSave.
func SignInState(d Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			req := r
			ctx := templates.WithSignIn(r.Context(), func() bool { return signedIn(d, req) })
			r = r.WithContext(ctx)
			next.ServeHTTP(&noStoreWriter{ResponseWriter: w, signedIn: func() bool { return IsSignedIn(r) }}, r)
		})
	}
}

// noStoreWriter marks an HTML answer to a signed-in request no-store when
// its header goes out (VAQ-304), so Back after Sign out on a shared phone
// shows no cached tracker page. Only a response that is HTML and names no
// Cache-Control of its own is touched; the sign-in state is read, once, only
// then. Other answers (static files, event streams, attachments) keep theirs.
type noStoreWriter struct {
	http.ResponseWriter
	signedIn func() bool
	done     bool
}

func (n *noStoreWriter) WriteHeader(code int) {
	if !n.done {
		n.done = true
		h := n.Header()
		if h.Get("Cache-Control") == "" && strings.HasPrefix(h.Get("Content-Type"), "text/html") && n.signedIn() {
			h.Set("Cache-Control", "no-store")
		}
	}
	n.ResponseWriter.WriteHeader(code)
}

func (n *noStoreWriter) Write(b []byte) (int, error) {
	if !n.done {
		n.WriteHeader(http.StatusOK)
	}
	return n.ResponseWriter.Write(b)
}

// Unwrap lets http.NewResponseController reach the real writer.
func (n *noStoreWriter) Unwrap() http.ResponseWriter { return n.ResponseWriter }

// signInStillHolds is signedIn judged on the session store as it is now, for
// a request that outlives its sign-in check (the live stream, VAQ-307).
func signInStillHolds(d Deps, r *http.Request) bool {
	after, err := d.R.SessionsValidAfter(r.Context(), d.Actor.ID)
	if err != nil {
		return false
	}
	return d.SignIn.Current(r, after)
}

// signedIn reports whether r's browser is signed in as the owner.
func signedIn(d Deps, r *http.Request) bool {
	if d.SignIn.ActorID(r) != d.Actor.ID {
		return false
	}
	after, err := d.R.SessionsValidAfter(r.Context(), d.Actor.ID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) && r.Context().Err() == nil {
			d.Logger.ErrorContext(r.Context(), "read sign-in", "err", err)
		}
		return false
	}
	return d.SignIn.SignedIn(r, after)
}

// IsSignedIn is the gate's question: SignInState's answer for r.
func IsSignedIn(r *http.Request) bool { return templates.SignedIn(r.Context()) }

// signInNext is where a sign-in lands: next when it is a local path that
// isn't the sign-in page and holds no backslash or control character even
// once decoded, else /.
func signInNext(next string) string {
	if !isLocalPath(next) {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || !isLocalPath(u.Path) {
		return "/"
	}
	if u.Path == "/signin" || strings.HasPrefix(u.Path, "/signin/") || u.Path == "/signout" {
		return "/"
	}
	return next
}

// signInPage renders /signin with status.
func signInPage(w http.ResponseWriter, r *http.Request, d Deps, status int, next, msg string) {
	if next = signInNext(next); next == "/" {
		next = ""
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, r, d, status, templates.SignInPage(templates.SignInView{Next: next, Error: msg}))
}

// SignInPage is GET /signin. A browser already signed in goes on to next.
func SignInPage(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		next := r.URL.Query().Get("next")
		if IsSignedIn(r) {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, signInNext(next), http.StatusSeeOther)
			return
		}
		signInPage(w, r, d, http.StatusOK, next, "")
	}
}

// SignInPost is POST /signin: the limiter reserves a try for the client
// address first (429 past it, whatever the password; the total is kept apart
// for a loopback Host, VAQ-302), then the password is
// checked, at most two at once. A right password gives the try back, signs
// the browser in as the owner and goes to next; a wrong one shows the same
// sentence every time.
func SignInPost(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		addr := signin.ClientIP(r, d.Cfg)
		loopback := signin.Loopback(r, d.Cfg)
		next := r.PostFormValue("next")
		if !d.Limiter.Try(addr, loopback) {
			d.Logger.WarnContext(ctx, "sign in refused", "addr", addr, "reason", "limit")
			signInPage(w, r, d, http.StatusTooManyRequests, next, msgTooManyTries)
			return
		}
		password := r.PostFormValue("password")
		var checkErr error
		ok, err := d.Limiter.Check(ctx, func() bool {
			ok, _, err := core.CheckPassword(ctx, d.R, password)
			checkErr = err
			return ok
		})
		if err != nil {
			return // the request ended while it waited
		}
		if checkErr != nil {
			serverError(w, r, d, checkErr)
			return
		}
		if !ok {
			d.Logger.WarnContext(ctx, "sign in refused", "addr", addr)
			signInPage(w, r, d, http.StatusOK, next, msgWrongPassword)
			return
		}
		d.Limiter.Refund(addr, loopback)
		if err := d.SignIn.SignIn(w, r, d.Actor.ID); err != nil {
			serverError(w, r, d, err)
			return
		}
		d.Logger.InfoContext(ctx, "sign in", "addr", addr)
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, signInNext(next), http.StatusSeeOther)
	}
}

// SignOutPost is POST /signout: this browser's sign-in ends.
func SignOutPost(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := d.SignIn.SignOut(r); err != nil {
			serverError(w, r, d, err)
			return
		}
		d.Logger.InfoContext(r.Context(), "sign out", "addr", signin.ClientIP(r, d.Cfg))
		redirectWithFlash(w, r, flash.Success, "Signed out.", "/signin")
	}
}

// SignOutAllPost is POST /profile/signout-all, "Sign out of every
// browser": core ends every sign-in, this one too.
func SignOutAllPost(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := d.Core.EndSignIns(r.Context(), d.Actor.ID); err != nil {
			invalidOrError(w, r, d, err, func(fields map[string]string) {
				redirectWithFlash(w, r, flash.Error, firstField(fields), "/profile")
			})
			return
		}
		if err := d.SignIn.SignOut(r); err != nil {
			serverError(w, r, d, err)
			return
		}
		d.Logger.InfoContext(r.Context(), "sign out", "addr", signin.ClientIP(r, d.Cfg), "every", true)
		redirectWithFlash(w, r, flash.Success, "Signed out of every browser.", "/signin")
	}
}

// SessionStoreError answers a request whose session the store failed to
// load or save: logged through d.Logger, the themed 500 drawn as a
// signed-out page (no sidebar, nothing read), never the store's text.
func SessionStoreError(d Deps) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		ctx := r.Context()
		d.Logger.ErrorContext(ctx, "session store", "err", err, "request_id", middleware.GetRequestID(ctx))
		r = r.WithContext(templates.WithSignIn(ctx, func() bool { return false }))
		w.Header().Set("Cache-Control", "no-store")
		render(w, r, d, http.StatusInternalServerError, templates.ErrorPage())
	}
}

// firstField is a refusal's message, for a toast.
func firstField(fields map[string]string) string {
	for _, m := range fields {
		return m
	}
	return "Something went wrong."
}
