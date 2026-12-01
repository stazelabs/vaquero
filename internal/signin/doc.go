// Package signin is hosted mode's browser sign-in: the session managers, the
// limit on wrong passwords and the rule for a request's client address. It
// holds no route and no page; the router wires it in.
//
// What is trusted. The Host header is trusted only after HostCheck has
// refused every name that is neither the public host (VQ_PUBLIC_URL) nor a
// loopback name, so a request here names one or the other. The client-address
// header (VQ_CLIENT_IP_HEADER) is trusted only on a request whose Host is the
// public host, because a proxy sets it there; on a loopback Host the peer
// address is used, and a value that is not an IP address is ignored. The
// address feeds only the rate limiter and the request log.
//
// The two cookies (AE-R1). Two scs managers share one store, the
// web_sessions table, and the Host picks one. On the public Host, when
// VQ_PUBLIC_URL is https, the cookie is __Host-vq_signin: Secure, Path /, no
// Domain, so a browser sends it nowhere else. On a loopback Host the cookie
// is vq_signin and not Secure, so the owner can sign in at the address the
// laptop uses. Neither cookie is sent to the other's host, and the public one
// is never weakened. A session also records which side signed it in and is
// refused on the other, because the loopback cookie travels over plain http
// and any local server could read and replay it. Both are HttpOnly and SameSite=Lax.
//
// The limit on wrong passwords (VAQ-302). Tries are limited per client
// address and, within a minute, in total; the total is kept separately for a
// loopback Host and for the public one (Loopback), so a flood through the
// tunnel cannot lock the owner out of the laptop's own sign-in. ngrok passes
// the public Host, so tunnel traffic never spends the loopback total. The
// per-address limit and the two concurrent password checks are shared.
//
// What ends a sign-in. Signing out destroys the row. A session ends 90 days
// after it began (Lifetime) or after 30 days without a request (IdleTimeout,
// slid at most once an hour so a page view does not write), so use keeps a
// sign-in alive for up to 90 days. The token is
// renewed at sign-in, so a token set before it is no use afterwards. A
// password change or "Sign out of every browser" deletes every row and stamps
// users.sessions_valid_after; SignedIn then refuses a session whose
// signed_in_at is not after that instant, even one an in-flight request wrote
// back. Both instants are internal/timefmt strings, which are fixed-width UTC
// and sort lexically, so they are compared as strings.
//
// web_sessions is written only by this package's store and by core's
// SetPassword and EndSignIns (AE-R5). Sessions are presence, not records:
// they raise no events and are never exported.
//
// New builds the two managers over one store on web_sessions (reads on the
// reader, writes on the writer, the hour-long slide throttle, ported from
// startcase). A destroyed session's token is tombstoned for 10 minutes, so a
// request in flight can't write it back (VAQ-306). In hosted mode every HTML
// answer to a signed-in request is no-store, /static/* and /healthz skip the
// session, and the event stream re-checks its sign-in every 30 s and ends
// without one (VAQ-304, VAQ-305, VAQ-307). Limiter: Try reserves, Refund
// gives back after a right password, Check runs at most 2 password checks at
// once; 5 failures a minute per address, 30 in all. ClientIP trusts
// VQ_CLIENT_IP_HEADER only on the public Host (the last X-Forwarded-For
// entry).
package signin
