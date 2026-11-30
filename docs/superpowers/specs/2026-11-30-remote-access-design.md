# Remote access: owner sign-in and hosted mode's first slice

Status: approved by the owner (2026-11-30). VAQ-267 is its epic.

## Why

The owner wants to use their own Vaquero, with their real VAQ data, from outside the laptop: first through an ngrok tunnel, then on the public internet (fly.io). Others will want the same path for themselves: individuals and small teams running their own Vaquero. Today a local Vaquero has no sign-in: every web request reaching loopback acts as the owner, and the Host check refuses any name but localhost. A tunnel forwards the internet to that loopback server, so opening the Host check without sign-in would hand the whole tracker to anyone with the URL.

This is the first of four pieces, in this order:

1. **Remote access (this document):** the owner signs in; Vaquero answers its public address; ngrok is documented.
2. **Public hosting:** a container image and a fly.io config; then invites and roles (VAQ-104) for small teams.
3. **Public read-only projects:** the owner marks a project readable by anyone (demos, open-source projects); only signed-in users change anything.
4. **The landing page:** a separate static site (one page: intro, overview, call to action, links to GitHub for downloads), published from the repo to Cloudflare or fly.io by a manually started workflow. Never in the binary (owner, 2026-11-30): every Vaquero anyone runs would otherwise greet visitors with Vaquero's marketing.

Pieces 2 to 4 get their own designs when they come up.

## Goals

- The owner reaches their real Vaquero (the Homebrew one, VAQ data) through `ngrok http 7878` from a phone or another machine, signs in with a password, and uses every page as on the laptop.
- Nobody without the password sees or changes anything: no page, no attachment, no API or MCP call, no static file that leaks data.
- The same build, unchanged, runs on fly.io later (piece 2 adds only packaging and docs).
- Agents and the CLI keep working, locally and from another machine, through API tokens.

## Non-goals

- More than one user, invites, roles, admin rights (VAQ-104, piece 2).
- Passkeys (follow-up ticket; the design already names `go-webauthn`).
- Email: password reset is a command on the machine, no mail provider.
- Public read-only projects (piece 3), the landing page (piece 4), a container image (piece 2).
- Syncing a local and a hosted instance (the design's standing non-goal).

## Anti-goals (a failure even if it works)

- Any request that acts as the owner without a signed-in session or a valid API token, through any surface or Host, while hosted mode is on.
- A first-run window where whoever reaches the URL first sets the password.
- Local mode changing in any way: a Vaquero without `VQ_MODE=hosted` behaves exactly as today (loopback only, no sign-in, same Host allowlist).
- Security that lives only in ngrok's (or fly's) settings.

## Approaches considered

- **A. ngrok's edge sign-in.** Vaquero accepts one configured public host and trusts what ngrok lets through. Smallest, but the protection is entirely ngrok's configuration, nothing carries to real hosting, and others running their own Vaquero would each have to get it right. Not chosen.
- **B. Vaquero's own sign-in, owner first (chosen by the owner).** Hosted mode arrives with exactly one user, the owner; ngrok is only transport. Everything carries to fly.io.
- **C. Full hosted mode first** (users, roles, invites, deploy). Weeks before the owner can try it from a phone. Not chosen; it is pieces 1 and 2 in order.

## The design

### Turning it on

- `VQ_MODE=hosted` stops being refused at boot. Hosted mode requires `VQ_PUBLIC_URL` (an absolute `https://` URL, or `http://` only for a loopback host, for testing): the server refuses to start without it, with a message naming it. Both may be set in the environment or in `{data dir}/vaquero.env` (already the place for `VQ_` keys), so the Homebrew service picks them up with no change to the formula.
- **Hosted mode behaves like local mode except for sign-in, the Host list and the bind address** (builder check, controller's call): while the owner is the only user, everything the code now switches off when `Mode != ModeLocal` stays on: `Vaquero-Agent` with the owner's token acts as that agent (`router.go` passes `Local` to the token middleware; it becomes "one user", not "local mode"), and the local owner's session hook finds agent sessions by process ancestry (`api_sessions.go`). VAQ-104 revisits both for teams.
- In hosted mode `VQ_ADDR` may be any address (fly binds `0.0.0.0:8080`); for the ngrok case it stays `127.0.0.1:7878`.
- The Host allowlist in hosted mode is the public URL's host plus the loopback names (so the owner's laptop browser and the CLI keep reaching `127.0.0.1:7878`). Cross-origin protection and the `Origin` checks treat the public URL as same-site.
- Local mode is untouched (`TestWorkflowOffUnchanged` and the existing Host tests stay as they are; new tests hold that local mode has no sign-in page, no session cookie and the same allowlist).

### Sign-in everywhere

- With hosted mode on, every web route except the sign-in page, its POST, the static assets it needs, `/healthz`, the favicon and `/about/licenses` (linked from every footer, the sign-in page's too; it holds no data) requires a signed-in session; anything else redirects to `/signin?next={local path}` (`isLocalPath` is the one check), or answers 401 for htmx and JSON requests. **Loopback is not exempt:** ngrok's traffic also arrives over loopback, so the peer address proves nothing. The owner signs in once on the laptop too (the owner chose to point ngrok at the real instance, knowing this).
- Attachments, attachment previews, the live update stream, `/palette`, `/suggest/tickets`, git views and every htmx partial are behind the same check. A test walks the router and holds that every route but the named few refuses a request with no session.
- `/api/v1` and `/mcp` keep requiring an API token exactly as today; a session cookie never authorizes them, and a token never opens a web page.
- The sign-in page is one field (password; the user is the owner) in the existing look, no sign-up link.

### The password

- Set or changed only with a command on the machine: `vaquero password` (prompts twice without echo; or reads one line from stdin for scripts). With the server running it goes through an `/api/v1` route (documented like every route) to core, which accepts it only from the owner acting directly, the same rule as the gate (N-R6) and the repo settings (P2-R1): the owner's own token, no `Vaquero-Agent`, no `--agent`, never through MCP, never a minted token ("Only the owner sets the password, from the machine Vaquero runs on."). So a remote profile can't set it. It writes one event, `owner.password_set`, whose payload holds no secret, in a kind group. On fly it runs through `fly ssh console`.
- A hosted server with no password set refuses to start: "Hosted mode needs a password: run `vaquero password` first." So there is no first-visitor window. (With the server stopped, `vaquero password` takes the data-directory lock like `backup restore` and calls core in-process, so the write is still core's, with its event; this is not a new exception to "only core writes".)
- Stored as argon2id (`golang.org/x/crypto/argon2`, already in the module graph at startcase's version), with a per-password salt and parameters stored beside the hash. Minimum length 12; no other rules.
- Changing the password ends every other session.

### Sessions

- Server-side sessions through `alexedwards/scs/v2` with a SQLite store, at startcase's versions (ported from startcase's `internal/auth`, its session store driver-agnostic over the existing writer pool). The table is not `sessions` (agent sessions, 0017) but `web_sessions`; the UI says "signed-in browsers", never "sessions", for these.
- **Export, import and backups:** the password and signed-in browsers are never exported, like token hashes (the 2026-11-18 design: actors arrive without sign-in details). An import into a hosted data directory therefore needs `vaquero password` before the next hosted boot, which refuses with the same message; restoring a snapshot restores the password as it was then. Both are stated in the help article. The fixture carries the new tables empty.
- Cookie: HttpOnly, SameSite=Lax, `Secure` whenever the request reached Vaquero over https (the public URL); the builder decides how a loopback http request on the laptop gets a cookie its browser accepts, without weakening the public one. 30 days, renewed as used; the token is rotated at sign-in.
- "Sign out" in the owner's menu ends this browser's sign-in; "Sign out of every browser" (on the profile page) ends all of them.
- HSTS (`max-age` one year, no preload) when the public URL is https.

### Abuse limits

- Failed sign-ins are rate-limited per client address and overall (for example 5 per minute per address, 30 per minute in total), with a constant-time comparison and the same answer for every failure. Behind a proxy the client address comes from a header only when `VQ_CLIENT_IP_HEADER` names it (`X-Forwarded-For`'s last entry for ngrok, `Fly-Client-IP` for fly), and only for a request whose Host is the public URL's; otherwise the peer address. A local process forging that header can only spend its own budget and the overall one, and it already holds the token file. `Secure` and HSTS follow the same rule: a request whose Host is the public URL's host, when the public URL is https, is treated as https; a loopback Host is not.
- Every sign-in, failure (address only, never the attempted password) and sign-out goes to the request log only. Setting or changing the password is the one event (controller's call: a row in Activity for each sign-in is noise).
- Upload limits, body limits and timeouts stay as today; VAQ-114 (hosted timeouts vs a 10 MB upload) is measured in this piece over a real tunnel, because ngrok is the first non-loopback path; if a 10 MB upload fails, the timeouts are fixed here.

### Agents, tokens and the CLI

- The owner's token and minted tokens work as today; `Vaquero-Agent` with the owner's token keeps acting as that agent while the owner is the only user (VAQ-104 revisits it for teams).
- The CLI reaches a remote Vaquero with a saved profile (`vaquero server add NAME URL`, a token): already built; the help article shows it with the ngrok URL.
- `vaquero mcp` (the stdio bridge) works against a remote profile.

### ngrok

- A help article, "Remote access", covers: setting `VQ_MODE=hosted`, `VQ_PUBLIC_URL` and `vaquero password`; `ngrok http 7878 --url {your static domain}` (a static domain, so the public URL stays the same); what is exposed and what isn't; turning it off again. It names ngrok only as an example of a tunnel (the copy rule against naming competing products doesn't cover infrastructure, but keep it to one example).
- No ngrok code, config or dependency in Vaquero.

## Constraints

- Every hard invariant in CLAUDE.md holds; the two this design changes, in the same commit as the code: "`VQ_MODE=hosted` is refused at boot until Phase 4 adds sign-in" (now: hosted mode needs a public URL and a password, and has one user) and "Local mode binds loopback only…" (unchanged for local; hosted named).
- Dependency versions match startcase's `go.mod` (scs v2.9.0 and its sqlite3store at startcase's pseudo-version; `x/crypto` v0.57.0).
- One migration for the password and the session table, numbered after the newest in main when the run starts; fixture rules as usual.
- Local-first: nothing here phones home; hosted mode is opt-in.
- Never use the owner's data directory or port 7878 in tests or dev builds; the owner flips their own instance to hosted mode after the release.

## Left to the builder

- Where the password hash lives (a column on the owner's actor row, or a `users` row attached to it as the design foresaw; prefer the latter if it costs no more, since VAQ-104 needs it).
- The loopback cookie question above.
- The exact rate-limit numbers and their implementation (standard library only).
- The sign-in page's copy within the copy rules, and where Sign out sits.
- How the router test enumerates routes.

## Calls made after the builder check (controller's, for the owner to check)

1. The password is set only by the owner acting directly (N-R6's rule), never by an agent, MCP, a minted token or a remote profile.
2. Hosted mode keeps local mode's agent behaviour (`Vaquero-Agent` with the owner's token, session ancestry) while there is one user.
3. `VQ_CLIENT_IP_HEADER` names the client-address header, trusted only on the public Host; https-ness follows the Host too.
4. Password and signed-in browsers are never exported; import and restore behave as stated.
5. A stopped-server password write goes through core in-process under the lock.
6. Only the password change is an event; sign-ins are logged, not in Activity.
7. VAQ-114 is measured and, if it fails, fixed in this piece.
8. `/about/licenses` is public; the sign-in store is `web_sessions`, called "signed-in browsers".

## Done when

- With hosted mode and a password, through a real ngrok tunnel to a scratch instance (never the owner's), a phone signs in and uses board, ticket page, Live and an attachment; a second browser with no session gets nothing but the sign-in page; `curl` without a cookie gets 401 or a redirect on every route the router test lists.
- The CLI and an MCP client work against the tunnel with a token.
- Local mode is byte-identical in behaviour (existing tests unchanged).
- The help article and CLAUDE.md are updated; VAQ-267 is done.
