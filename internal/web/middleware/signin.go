package middleware

import (
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// RequireSignIn is hosted mode's gate (VAQ-267): a request that public does
// not let through and whose browser is not signedIn is refused before any
// handler reads the tracker. htmx and JSON requests get 401 with an empty
// body; any other gets 303 to /signin, carrying a GET's path and query as
// next. Both answers are no-store. The router puts it after CrossOrigin and
// before the faces and the sidebar, and never on /api/v1 or /mcp.
func RequireSignIn(signedIn func(*http.Request) bool, public func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if public(r) || signedIn(r) {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			if r.Header.Get("HX-Request") == "true" || prefersJSON(r) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			to := "/signin"
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				if n := r.URL.RequestURI(); n != "/" && localPath(n) {
					to += "?next=" + url.QueryEscape(n)
				}
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
		})
	}
}

// SignInPublic is what hosted mode serves with no sign-in: the sign-in
// page and its POST, the static assets, /healthz and the licences (linked
// from every footer; they hold no data). A path that arrived encoded, or a
// static path that isn't clean (/static/../admin), is not public.
func SignInPublic(r *http.Request) bool {
	if r.URL.RawPath != "" {
		return false
	}
	p := r.URL.Path
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case p == "/signin":
		return get || r.Method == http.MethodPost
	case p == "/healthz", p == "/about/licenses":
		return get
	case strings.HasPrefix(p, "/static/"):
		return get && path.Clean(p) == p
	}
	return false
}

// prefersJSON is whether r's Accept puts application/json before any HTML.
func prefersJSON(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept"), ",") {
		t, _, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		switch t {
		case "application/json":
			return true
		case "text/html", "application/xhtml+xml", "*/*":
			return false
		}
	}
	return false
}

// localPath is whether s is a path on this site (one leading "/", no
// backslash, no control character); the sign-in POST checks next again.
func localPath(s string) bool {
	return strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") && !strings.ContainsRune(s, '\\') &&
		strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}
