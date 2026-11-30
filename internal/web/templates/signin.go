package templates

import (
	"context"
	"sync"
)

type signInKey struct{}

// WithSignIn marks a hosted-mode request (VAQ-267): signedIn answers, once
// and on first use, whether its browser is signed in. Local mode never sets
// it, so every page draws as it always has.
func WithSignIn(ctx context.Context, signedIn func() bool) context.Context {
	return context.WithValue(ctx, signInKey{}, sync.OnceValue(signedIn))
}

// SignInOn reports whether the request is in hosted mode, where pages carry
// Sign out and the profile page its signed-in browsers.
func SignInOn(ctx context.Context) bool {
	_, ok := ctx.Value(signInKey{}).(func() bool)
	return ok
}

// SignedIn reports whether a hosted-mode request's browser is signed in;
// false without WithSignIn.
func SignedIn(ctx context.Context) bool {
	f, ok := ctx.Value(signInKey{}).(func() bool)
	return ok && f()
}

// signedOut is a hosted-mode request with no sign-in: a public page (the
// licences), drawn in PublicShell, without the sidebar or the owner's face.
func signedOut(ctx context.Context) bool {
	return SignInOn(ctx) && !SignedIn(ctx)
}

// SignInView is the sign-in page: where to go after, and the refusal.
type SignInView struct {
	Next  string
	Error string
}
