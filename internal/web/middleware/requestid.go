// Package middleware holds the HTTP middleware chain: request ids, panic
// recovery, the Host check, the request log, security headers, the CSP
// nonce, cross-origin refusal, hosted mode's sign-in gate (signin.go) and
// the body limit. The request log carries
// method, path, status, duration and request id only: never a header or a
// query string.
//
// By name: Origin; APIToken (the Vaquero-Agent rule, OneUser; APITokenHash
// for the password route); RequireSignIn (hosted: 303 to /signin?next=, 401
// for htmx and JSON, no-store); SecurityHeaders (HSTS max-age=31536000 only
// on the public https Host); HostCheck; the request log (redactPath: no
// query); the CSP nonce; CrossOrigin; BodyLimit (uploadRoutes);
// UploadDeadline (an upload route's body gets 5 minutes to arrive and 6 to
// answer from its first read, so a request refused before its body is read
// keeps the server's 30 s and 60 s; a timed-out upload answers 408,
// VAQ-114); CurrentPath.
package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
)

type ctxKey int

const requestIDKey ctxKey = 0

// RequestID tags each request with a random id, echoed in X-Request-Id.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

// GetRequestID returns the request id, or "".
func GetRequestID(ctx context.Context) string {
	s, _ := ctx.Value(requestIDKey).(string)
	return s
}
