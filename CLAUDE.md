# CLAUDE.md

Rules for this repo. Keep it short; feature detail goes in the package's doc comment. Outside contributors: CONTRIBUTING.md.

## Summary

Vaquero is an agent-native, local-first, lightweight ticket tracker with coordination primitives for agents: one Go binary, one SQLite file. Local mode (one person, loopback, no sign-in) by default; hosted mode (`VQ_MODE=hosted`, the owner signs in at a public address; VAQ-267, docs/superpowers/specs/2026-11-30-remote-access-design.md).

- Design and direction (the authority on what Vaquero is, its principles and the order of work; VAQ-341): docs/superpowers/specs/2026-12-01-vaquero-design-revised.md. It replaces the 2026-11-18 design and the 2026-11-26 direction reset, kept as records. The rules below describe the code as built; where the design changes one (the workflow's on and off, Hold and Go, git only through `internal/gitread`, only the owner answers), the rule changes with the run that builds it. Releasing: docs/RELEASING.md.
- Plans: docs/superpowers/plans/ up to run U; from run Y a plan, its rulings and progress are Vaquero records, with no ledger, plan copy or scratch file in the repo or a worktree; settled specs go to docs/superpowers/specs/ (VAQ-236). docs/BACKLOG.md is history.
- Work list: the VAQ project in the owner's Vaquero (Homebrew, http://127.0.0.1:7878; `vaquero tickets VAQ`, `vaquero ticket show VAQ-N`). File deferred work and questions there; move a ticket to done when it ships.
- A run's plan sits on its epic, approved by a Vaquero decision; a review finding is its own ticket or dropped with a reason. Its tickets go In progress before the first task, In review at the merge approval, Done once merged (Vaquero does it from run W; by hand until the owner runs that release). Before the merge approval, push the run's own branch, run `gh workflow run ci.yml --ref BRANCH`, and ask once it passes, naming the CI run (VAQ-319). The owner decides plans, merges and releases (decision on VAQ-319, 2026-12-01): an approved merge includes pushing main; an approved release includes test- or CI-only fixes needed to get it green, each named in the release record, and re-running the release workflow. Anything else new on main waits for the owner. `.vaquero/workflow.md` is the agents' narrower copy: the work prompt never pushes main; the controller does, after an approved merge.
- Never use a dev build or the test port against the owner's data directory.
- Ported from startcase and healthcheck-email (read-only): /Users/cstaszak/Stazelabs/projects/startcase/docs/superpowers/plans/2026-11-17-porting-map.md.

## Commands

    make tools         # one-time
    make gen           # every generator (output committed); npm ci first in a new worktree
    make dev           # air on 127.0.0.1:7879 (7878 is a real vaquero's)
    make test
    make test-changed  # changed packages and importers; e2e if templates, CSS or app.js changed
    make e2e           # browser tests (internal/e2e), E2E_SHARDS (4) shards; skipped without Chrome

`make` lists every target; give a new one a `## description`.

Per-task gate, before each commit touching Go, SQL, templ or CSS: `make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test-changed`. Full gate, once per run before the merge approval: the same with `make test`, plus `VQ_E2E_REQUIRE_CHROME=1 make e2e` when the run changed a page, template, CSS or app.js. `make ci` adds `cover-check`. e2e runs `eachSize` tests at 1280 px light, `eachLayout` ones (layout, theme) at all eight; the gate workflow sets `VQ_E2E_ALL_SIZES=1` (every size) and `VQ_E2E_REQUIRE_CHROME=1`. `make vet` and `make lint` cover `-tags e2e`. A test reading outside its package needs a line in `scripts/testchanged`'s `alsoRead` or `wholeTree`. `.vaquero/workflow.md` is the agents' copy of the gate, commits, merge and hard stops; change both together (`TestVaqueroWorkflowSettings`).

## Package map

What each owns and its tests; the package comment has the rest. Area rules: `.claude/rules/`.

- root `legal.go` (`License()`, `Notice()`); `internal/legal` (`TestThirdPartyCoversEveryLinkedModule`).
- `cmd/vaquero`: `serve` and the CLI, an `/api/v1` client (`serviceProbe`, replaced in `TestMain`; `TestUsageListsEveryCommand`, `TestRedactNeverLeaks`, `TestWorkflowTextsNameOnlyWhatExists`, `TestAuditPacksNameOnlyWhatExists`).
- `internal/config` (`VQ_*`, `vaquero.env`, `Redact`), `internal/version`, `internal/lockfile`, `internal/logfile`, `internal/procs`, `internal/client` (the CLI's HTTP client).
- `internal/db`: pools, migrations, sqlc `gen`, search, backups; `dbtest.New(t)` (`TestSearchCommentSnippetsInOnePass`, `TestTicketHistoryUsesIndexes`, `TestFixturesMigrateToHead`).
- `internal/core`: the only tracker writer (`TestEveryOperationEmitsOneEventOrNothing`, `TestEveryKindInAGroup`, `TestSetCriterionRules`, `TestApprovalHashIgnoresCriterionState`); `internal/core/coreseed` (`TestSeedCarriesThisReleasesPayloads`).
- `internal/api` (the API's JSON types and errors), `internal/archive` (export, import), `internal/blobs` (`blobtest.Run`), `internal/thumbs`, `internal/qr` (no dependency; goldens from a reference encoder, `FuzzEncode`), `internal/idgen`, `internal/timefmt`, `internal/units`, `internal/apitoken`.
- `internal/gitread`: all git; the comment is the security model (`TestOnlyGitreadRunsGit`, `TestHostileRepoConfig`, `TestFetchUsesOnlyTheUsersCredentialHelpers`). `internal/runs`: a run's state, read only.
- `internal/readiness`: the workflow gate (`TestReadinessGitBatched`; in handlers `TestWorkflowOffUnchanged`, `TestWorkflowOffRunsNoGit`).
- `internal/criteria`: parses and marks a description's acceptance criteria (`FuzzMark`). `internal/board`: read models in fixed reads (`TestProjectStats`, `TestProjectsStatsOneQuery`, `TestBoardCriteriaOneQuery`). `internal/sweep`: the 30 s ticker.
- `internal/workflow`: prompts, packs, settings (`TestWorkPromptSafety`, `TestVaqueroWorkflowSettings`, `TestVaqueroAuditPacks`, `TestQAPackRunsOnlyTheScratchBinary`, `TestQAPackCheckerCatches`).
- `internal/mcpserver`: `POST /mcp` (`TestMCPToolList`, `TestMCPToolsMatchTheAPI`, in handlers). `internal/search`.
- `internal/help`: the docs (`TestMarkdownArticleExamples`, `TestWorkflowPromptsDocumented`). `internal/markdown`: rendering, the linker (`TestControlHrefIsNoLink`, `FuzzLinks`).
- `internal/signin`: hosted sign-in. `internal/web`: `router.go` (`TestEveryWebRouteNeedsSignIn`, `TestLocalModeHasNoSignIn`), `waiting.go` (a hosted server before its password). Root `fly_test.go` holds `Dockerfile` and `deploy/fly/fly.toml`. `internal/web/middleware`, `internal/web/flash`.
- `internal/web/handlers`: pages and `api_*.go` (`TestHandlersNeverWriteDirectly`, which bans `d.Touch.` and `d.MCPCalls.`; `TestDecisionsListBatched`, `TestDecisionAnswerGolden`, `TestEventsAPIUnchanged`).
- `internal/web/templates` (`TestFocusOutlineHasARing`, `TestNoShadowsOrBigRadii`, `TestWallTokensOnlyInWall`, `TestThemeTokens`), `internal/web/icons`, `internal/web/static`, `internal/web/webtest`.
- `internal/e2e`: chromedp on webtest; waits on page state, never sleeps or uses `--window-size`.

## Hard invariants

- Module `github.com/stazelabs/vaquero`, binary `vaquero`, `go 1.27.0`, `toolchain go1.27.3`, `CGO_ENABLED=0`; env prefix `VQ_`; Apache 2.0; macOS and Linux (Windows via WSL 2, VAQ-156).
- Dependencies match startcase's `go.mod`. No ORM, cgo SQLite, React, validation library, testify or cobra; `chromedp` in tests only (`e2e` tag).
- Local mode binds loopback, refuses a Host but `localhost`, `127.0.0.1`, `::1`, and has no sign-in, cookie or `/signin`.
- Hosted mode needs `VQ_PUBLIC_URL` to boot; until it has a password it waits, answering only `/healthz` and the password route and 503 "Hosted mode needs a password: run `vaquero password` first." to the rest (Sweep 6, for fly). One user; local mode plus sign-in, the public host, any `VQ_ADDR` (an unspecified bind: the local CLI dials loopback, `config.DialAddr`). A loopback Host name passes only from a loopback peer (VAQ-309); `GET`/`HEAD /healthz` passes any Host (fly's checks). Open on phone (VAQ-300) shows the page's address only, never a sign-in (VAQ-329). Every web route needs a sign-in but `/signin`, `/static/*`, `/healthz`, `/about/licenses`; `/api/v1` and `/mcp` take tokens only, and a token opens no page. Without `Deps.SignIn` and `Deps.Limiter` the router panics. Only the owner, directly, with the local token, sets the password (AE-R2: "Only the owner sets the password, from the machine Vaquero runs on."). Passwords and sign-ins are never exported.
- Migrations are append-only and forward-only; a branch's migration number reaches main only after every lower one has (goose refuses a gap).
- Only core writes criteria; a description save marks them (`AC-n`), numbers never reused; a criterion's state never changes the ticket's version or an approval's pin.
- IDs only from `internal/idgen`; instants stored only through `internal/timefmt`.
- One writer connection; in a transaction `gen.New(tx)`; request reads `Deps.R`.
- Only `internal/core` writes the tracker, each change with exactly one `events` row in its transaction. No event: `Heartbeat`, `TouchSession`, `PruneSessions`, `AddPendingAttachment`, `MoveDraft`, `DeleteStalePending`, `EndSignIns`. Handlers write only through `Deps.Core`. Outside core: `vaquero import` (`archive.Load`), migration backfills, `blobs` via `internal/blobs`, `web_sessions` via `internal/signin`, `SetPassword` and `EndSignIns` (AE-R5).
- CSP: no inline script or `style=`; `style-src 'self' 'nonce-{n}'`. All behaviour in `internal/web/static/js/app.js`.
- Templates use theme tokens only. No shadow but the sidebar's current mark, radius at most `rounded-md`, type at most `text-lg`; wall tokens only in Live's wall (X-R11, X-R17). `ok` (`--color-ok`) means done only (V-R8). Backdrops `backdrop:bg-scrim/40`, never `ink` (VAQ-213). Icons: Lucide via `internal/web/icons`; only `logo.templ` and `icon.templ` hold `<svg>`.
- Generated files (`*_templ.go`, `internal/db/gen`, `tailwind.css`) are committed; `make gen && git diff --exit-code` is clean.
- Docs are `internal/help/articles`, in the binary; a new command, shortcut or API route needs its line.
- Copy: "Vaquero" in prose, `vaquero` as a command; sentence case; no exclamation points; no competing products but the importer's lines (`vaquero import linear`, VAQ-8).
- Local-first: offline on defaults; network only when configured. No telemetry; never downloads or checks for releases.
- GitHub workflows are manual: never `push` or `pull_request` triggers (`TestWorkflowsHaveNoPushOrPullRequestTriggers`); actions pinned by SHA (`TestWorkflowActionsArePinnedBySHA`).
- Commits: `{Area}: {summary}`.
- One-line labels (titles, tag names, session names, branches, doing lines) refuse control and format characters through `core.HasFormat`, allowing ZWJ, variation selectors and tag characters inside a flag sequence only; `vaquero import linear` checks with it before writing. A run's branch is never main (any case) or a `refs/`, `heads/`, `remotes/`, `tags/` or special `*HEAD` name (VAQ-323).
- Git only through `internal/gitread` (VAQ-136). Reads never write or use the network; the one fetch is off by default, per project (`fetch_minutes`), writing only `refs/remotes/{remote}/` and `refs/vaquero/remote-tags/{remote}/`. A repo is untrusted: its config runs nothing; its content reaches no page unescaped and no terminal with control characters. Git batches: at most 4 at once, else 503 (VAQ-276).
- Agents: the owner's token with `Vaquero-Agent` acts as that agent (AE-R6); other tokens ignore the header. One live claim per ticket; claims lapse, never stolen; `unclaim` gives one up ("release" means a version). Claims are advisory: writes go through with `warning` (V-R12). MCP tools are API requests only.
- A ticket's `version` rises on every change; a stale save is refused (409; on the page a toast, the drafts kept; CLI exit 3). Updates change only named fields.
- API tokens: SHA-256 hashes, 9-character prefix, shown once; every refusal the same 401; never log one.
- Upgrades: Homebrew or a release archive. Releases: the manual `release` workflow, then `scripts/publish-formula.sh` (`TestPublishFormula`; RELEASING); it also publishes `ghcr.io/stazelabs/vaquero` for fly.io through `scripts/build-image.sh`, which the manual `image` workflow re-runs for an existing tag (docs/superpowers/specs/2026-12-01-fly-hosting-design.md). `VERSION` is the `v*` tag on HEAD, else `0.0.0-dev`.
- `testdata/upgrade/` keeps a database per release (`make fixture VERSION=X`); never edit, regenerate or delete a released one.
- One server per data directory (`vaquero.lock`); the local token is `{data dir}/token` (0600).
- Operator pages: `/admin` in `AdminShell`; settings shown through `config.Redact`.
- A changed project key frees the old one. Ticket keys `KEY-N` (any case, leading zeros: 301). A moved ticket gets a new number and keeps old keys (`ticket_old_keys`, `former_keys`); moving back takes a fresh one.
- Project delete, migrate, restore, import, `vaquero backup compact` and `vaquero attachment move` snapshot first (`{data dir}/backups`, `appdb.BackupKeep` = 7 per kind); no snapshot, no change.
- Footer: "© 2026 Purple Bongo, Inc. · A Stazelabs project", version, `/about/licenses`. Logo: the hat (`templates.logo`, `static/logo.svg`).
- Deliberate departures from the siblings: core owns every mutation; a password (passkeys VAQ-299); an HTTP-client CLI.

## Agent workflow

Spec: docs/superpowers/specs/2026-11-25-agent-workflow-design.md.

- **Who answers:** only the owner, enforced in core. An agent relays the owner's words as relayer, never answers as itself; MCP answers are always relayed.
- **Approvals (VAQ-160):** only "Approve" approves. It pins requirement, plan, parent, repo files and an epic's unplanned descendants (VAQ-238); Approve after a change is refused. A ticket's approval is its own if it has a plan or one names it, else its nearest planned ancestor's, which must list it, nothing between changed; a cancelled ancestor covers nothing. Approvals count only in the ticket's project; moving deletes them. Readiness gives one reason ("Ask for plan approval.", "Changed since approval: {what}. Ask again.", "Its epic changed since approval: {what}. Ask again.", "Can't check its files: {why}.", "Approved, on hold. Press Go.") with `action` and `epic`. The tier never gates.
- **The gate is the owner's (N-R6):** only the owner, directly, turns the workflow on or off, changes the tier map or moves a ticket out of a workflow-on project.
- **The repo is the owner's (P2-R1):** only the owner, directly, changes repo path, main branch or remote ("Only the owner changes the repo settings."); `fetch_minutes` is open.
- **File pins:** an approval pins each referenced file by blob at main; a changed one reads as changed (PATH as {what}), an unreadable one "Can't check its files: {why}." Never a silent pass.
- **Prompts:** embedded, served by MCP and `vaquero workflow`; never read or write; name only what exists. Owner decisions are Vaquero decisions. Audits never fix code; a finding is a ticket.
- **Settings (VAQ-186):** `.vaquero/workflow.md` on main (gate, branches, commits, merge `merge` or `fast-forward` with optional CI, hard stops, audits); a prompt stops when a needed section is missing and never guesses. Triage re-tracks only among backlog statuses, asks the rest as one question naming no tickets, and never audits, codes or answers.
- **Runs (VAQ-137):** a project's tickets on one branch, merged together; Vaquero never merges, tags or pushes. A merge approval pins the branch head; Approve is refused once it moved or can't be checked (W-R15); typed text never approves (W-R28). A release approval pins its tag and each merged head (W-R16). A run is frozen while its merge approval is open or its latest Approve is unfollowed with the head on the branch or in main (W-R27, W-R32, W-R35, W-R36), and covers all open tickets (W-R34). Joining moves a ticket In progress, the merge ask In review, the sweep Done once the head is in main (W-R13, W-R14); a held Approve waits for Go. Later runs: `{number}-2`; resume only an unmerged run (VAQ-260, VAQ-263).
- **Move on or hold (VAQ-222):** with the workflow on, an answer with a step takes it in the same transaction or holds for the owner's Go; untold, it holds (no `move_on`, no `pair`). Agents wait until `held` is false. Workflow off never holds.
- **Sessions:** each `vaquero mcp` is a session (VAQ-234), attached only as the acting actor's own; the owner's hook finds one by ancestry only from a loopback peer on a non-public Host (VAQ-308). Presence: start, end, lapse are events; never exported. A shared worktree or branch warns, naming what the other holds (VAQ-285), never refuses; prompts check `list_sessions` and ask. Hooks: 2 s, exit 0, no server. With none live, pages render as before (`board.LoadNow`, `board.LoadLive`). Work this is decided on the server (`handlers/workthis.go`, VAQ-232).
- **Inbox:** `/inbox` and the ticket page answer through core as the owner; the sidebar counts Decide and Review.
- **Workflow off:** exactly as before, except runs, which work either way (W-R23) (`TestWorkflowOffUnchanged`).

## Rejected

mattn/go-sqlite3 (cgo), ORMs, gin/echo/fiber, React/Vite, Redis, validation libraries, testify, cobra, telemetry, Docker as a runtime requirement for local use.
