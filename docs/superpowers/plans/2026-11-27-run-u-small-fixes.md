# Run U: the small-fixes batch (VAQ-224) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship sixteen small, independent fixes (VAQ-115, 196, 197, 198, 199, 200, 201, 202, 205, 206, 207, 211, 215, 217, 219, 223) in one run, on branch `run-u` from main.

**Architecture:** Seven tasks grouped by the files they touch. No migration. One new sqlc query (Task 6). Each task is test-first and commits with `{Area}: {summary} (VAQ-N)`.

**Tech Stack:** Go 1.27, templ, sqlc (modernc SQLite), htmx 2, app.js, chromedp e2e (`-tags e2e`).

**Spec:** each ticket's description and acceptance criteria are its spec (`vaquero ticket show VAQ-N`). CLAUDE.md is the authority on invariants. Run S's and T's rules carry over (`.claude/rules/*`).

## Global Constraints

- Gate before every commit that touches Go, SQL, templ or CSS: `make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test`. A change to a page, a template, CSS or app.js also runs `VQ_E2E_REQUIRE_CHROME=1 make e2e`. At the end, `make ci`.
- Never point a dev build, a test or a server at port 7878 or `~/Library/Application Support/vaquero`. Never log or echo a token.
- Commit only named paths (never `git commit -a`). Trailer: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Subagents never edit CLAUDE.md or `.claude/`. Each task's report ends with a "Proposed CLAUDE.md wording" section; the controller applies it once, at the end.
- Copy: sentence case, no exclamation points, real counts ("Show 1 more"), and the product is "Vaquero". Help articles must keep `TestHelpLinksResolve` and the per-command, per-route, per-tool tests passing.
- Templates use theme tokens only; no `style=`, no inline script; glyphs only through `Icon`/`IconClass`.
- Workflow off behaves exactly as before: `TestWorkflowOffUnchanged` and `TestNoTierUIWithWorkflowOff` pass with goldens unchanged.
- No follow-up buckets. A review finding is its own ticket or dropped with a stated reason.

## Review Focus

1. **Search: a key that is also text.** "VAQ-12" must list VAQ-12 once, first, even when its own text matches too. `Vaquero-Total` must not double count it (Task 6 test `TestRunKeyHitCountedOnce`).
2. **Unknown flags on commands that need a server.** `vaquero ticket show --bogus` must exit 2 before any network call or server start (Task 1 test walks `cliCommands` with no server listening).
3. **`--json` with ordinary text.** Escaping C1 and DEL must leave every other byte untouched, multi-byte UTF-8 included: U+0080–U+009F are exactly `C2 80`–`C2 9F`, so only a `C2` lead byte followed by `80`–`9F` is rewritten, never a continuation byte of another character (é `C3 A9`, — `E2 80 94`) (Task 1 test `TestEmitEscapesOnlyC1AndDEL`).
4. **A refused inbox answer after a network failure.** A failed request clears the pending focus record, so the next answer still moves focus (Task 5 test).
5. **The list's last page.** 50 left shows "Show 50 more", 1 left "Show 1 more", none left shows no button (Task 2 tests).

---

### Task 1: CLI flags and JSON (VAQ-197, VAQ-198, VAQ-215)

**Files:**
- Modify: `cmd/vaquero/cli.go` (`(*cmd).parse` ~90-110, `splitVerb` ~119, `(*cmd).emit` ~328-335, the conflict print ~362)
- Modify: `cmd/vaquero/cli_cmds.go` (ticket's hand list ~499), `cmd/vaquero/cli_attach.go` (~34), `cmd/vaquero/cli_import.go` (~44)
- Test: `cmd/vaquero/cli_flags_test.go` (new), `cmd/vaquero/cli_subverb_test.go`, `cmd/vaquero/cli_git_test.go`

**Interfaces:**
- Produces: `func valuedFlags(fs *flag.FlagSet) []string` (a flag is valued unless its Value has `IsBoolFlag() bool` returning true); per noun a flag-registration helper (`ticketFlags(c *cmd)`, `attachmentFlags(c *cmd)`, `importFlags(c *cmd)`) used both by the verb handlers and, on a throwaway `cmd`, to build the valued names passed to `splitVerb`; `func escapeControls(b []byte) []byte`.

- [ ] **Step 1: Failing tests.**
  - `TestUnknownFlagNamed`: for every name in `cliCommands`, run `run([]string{name, <a verb if the noun needs one>, "--bogus"}, &out, &errb)` with `VAQUERO_SERVER` pointed at a closed loopback port; assert exit 2 and stderr starts with `vaquero: Unknown flag --bogus.` (keep today's prefix form; check `usageError.Error()`), and that nothing listened was dialled.
  - `TestValuedFlagsBeforeVerb` (extend `TestSubVerbAfterLeadingFlags`): for `ticket`, `attachment`, `import`, for each valued flag of each verb, `[noun, "--FLAG", "x", verb, …]` prints that verb's usage, not the noun's.
  - `TestValuedFlags`: a set with a string, an int and a bool flag gives the two valued names.
  - `TestEmitEscapesOnlyC1AndDEL`: `escapeControls` on JSON holding `"a\u007fb\u009bé—"` (raw bytes) gives `\u007f` and `\u009b`, keeps `é` and `—` as raw UTF-8, and `json.Unmarshal` of the result equals the input's decoded value.
  - `TestFileJSONHasNoRawC1`: `file --json` on a `gittest.Repo` file holding U+009B and 0x7f: output has no `0x7f` and no `C2 9B`; decoded text is exact.
- [ ] **Step 2:** Run `go test ./cmd/vaquero/ -run 'UnknownFlag|ValuedFlags|EmitEscapes|FileJSON'`; expect FAIL.
- [ ] **Step 3: Implement.**
  - `parse`: map the flag package's "flag provided but not defined: -x" to the hint `Unknown flag --x.` followed by today's dash hint. Its other errors ("flag needs an argument", "invalid value") get their text, capitalised, with the flag spelled `--x`.
  - Replace the three hand lists with `valuedFlags` over each noun's registration helper. The workflow noun already builds its list from `workflow.List()`; leave it.
  - `emit` and the conflict print pass their JSON through `escapeControls`, always, not only on a terminal (ruling U-R3).
- [ ] **Step 4:** Rerun Step 2, then the gate; expect PASS.
- [ ] **Step 5:** Commit `CLI: unknown flags are named, valued flags come from each command, --json escapes C1 (VAQ-197, VAQ-198, VAQ-215)`. Proposed CLAUDE.md wording: the `file` entry's "while piped output and `--json` are exact" becomes "piped output is exact, and `--json` is exact once decoded (DEL and C1 leave as `\u` escapes, VAQ-215)"; `splitVerb`'s note says the valued flags come from each command's own flags (VAQ-198).

### Task 2: Ticket page, settings and list polish (VAQ-199, 200, 201, 202, 207, 211)

**Files:**
- Modify: `internal/web/templates/tickets.templ` (`readinessBlock` ~561-568; References ~280-283; `ticketDecisions` heading ~531-551), `internal/web/templates/helpers.go` (`doneCategory`, `readyIcon` ~318-323: delete if unused), `internal/web/templates/projects.templ` (`workflowSection` ~602-605), `internal/web/templates/board.templ` (`ListPage` ~390-400; `ListGroup` ~38-46; `ListRows` ~443-463), `internal/web/templates/filters.templ` (~62), `internal/web/handlers/board.go` (where `Next` is set: ~171-175 and ~205-215)
- Test: `internal/web/handlers/approvals_test.go`, `refs_ui_test.go`, `help_test.go` (`TestContextualHelpLinks`), `focus_test.go` (`showMore`, `TestListDonePagesFifty`), a settings test in `projects_test.go`, a new template guard in `internal/web/templates` (`TestFocusOutlineHasARing`)

**Interfaces:**
- Produces: `templates.ListGroup.More int`, the number of rows the next press shows: `min(ListPageSize, len(Column.Cards)-Next)`.

- [ ] **Step 1: Failing tests.**
  - VAQ-199: the ticket page's Ready line contains the `ready` glyph's path (from `icons.UI("ready")`) inside a `text-accent` wrapper, and not the done glyph.
  - VAQ-207: a URL reference renders the `external` glyph's path, while a repo-path reference doesn't.
  - VAQ-200: `TestContextualHelpLinks` gains `"/p/VAQ/list": "the-board#the-list-view"`.
  - VAQ-201: the settings page contains "Only the owner turns the workflow on or off and changes the tier map.", and the ticket page with the workflow on contains "You answer as the owner." under its Decisions heading. With the workflow off neither ticket-page line shows (`TestNoTierUIWithWorkflowOff` unchanged).
  - VAQ-211: 120 done tickets show "Show 50 more" on page 1, "Show 20 more" on page 2 (the button sits at offset 100), and none on page 3. 51 done tickets show "Show 1 more". The `showMore` regexp becomes `Show (\d+) more`.
  - VAQ-202: `TestFocusOutlineHasARing`: every `focus:outline-none` in `internal/web/templates/*.templ` and `helpers.go` sits in a class string that also has `focus:ring`, `focus-visible:ring` or `focus:border`, or its element's row carries `focus-within:ring`.
- [ ] **Step 2:** `go test ./internal/web/...`; expect FAIL.
- [ ] **Step 3: Implement.**
  - The Ready mark copies the board card's `IconClass("ready", …)` with `text-accent`.
  - The external glyph is `IconClass("external", "h-3 w-3 shrink-0")` inside the link.
  - The list gets Focus's wrapper (`flex flex-wrap items-start justify-between gap-4`, `helpLink("the-board#the-list-view", "About the list")`).
  - The settings sentence uses the repository section's form.
  - The Decisions line is one muted `text-sm text-muted` paragraph.
  - The tag search gains `focus:ring-2 focus:ring-accent/30` (as `inputBase`). Fix `board.templ:275` and `inbox.templ:41,68` only if the guard finds no ring there.
  - `More` is set where `Next` is.
- [ ] **Step 4:** `make gen`, rerun the tests, then the gate and `VQ_E2E_REQUIRE_CHROME=1 make e2e`. Expect PASS, with `/p/WEB/list` still under 375 px wide.
- [ ] **Step 5:** Commit `Web: ready glyph, external links, the list's help link and Show N more, owner lines, the tag search's ring (VAQ-199, 200, 201, 202, 207, 211)`. One commit per ticket is fine too.

### Task 3: MCP withdraw_decision (VAQ-196)

**Files:** Modify `internal/mcpserver/tools.go` (args beside `answerDecisionArgs` ~186; `add(...)` beside `answer_decision` ~445; `toolNames` ~220-224, sorted), `internal/workflow/prompts/plan.md` (~76), `internal/help/articles/mcp.md` (row after `list_decisions`), `internal/help/articles/agent-workflow.md` (the decision tools line ~48). Test: `internal/web/handlers/mcp_test.go` (`frozenTools` ~65; new test).

**Interfaces:** Produces the tool `withdraw_decision` (`id` required, `note` optional, matching `APIDecisionWithdraw`'s body), one `POST /api/v1/decisions/{id}/withdraw` as the caller.

- [ ] **Step 1:** Failing test `TestMCPWithdrawDecision`: an agent asks a question through `ask_decision`, then withdraws it through `withdraw_decision`. Assert the state is withdrawn and the withdrawer is the agent. Withdrawing a decision the owner asked gives core's refusal as the tool's error. `frozenTools` gains the name.
- [ ] **Step 2:** `go test ./internal/web/handlers/ -run MCP ./internal/help/ ./cmd/vaquero/ -run Workflow`; expect FAIL.
- [ ] **Step 3:** Add the tool. In `plan.md`, replace `vaquero decision withdraw ID --agent NAME` with `withdraw_decision`, keeping "Never withdraw one someone else asked."
- [ ] **Step 4:** Rerun; gate. Expect PASS (`TestWorkflowTextsNameOnlyWhatExists`, `TestMCPToolsDocumented`).
- [ ] **Step 5:** Commit `MCP: withdraw_decision (VAQ-196)`. Proposed CLAUDE.md wording: "Each of the 29 tools", and `withdraw_decision` named beside `answer_decision`.

### Task 4: Hygiene (VAQ-205, VAQ-206)

**Files:** Modify `internal/timefmt/timefmt.go` (`FileStamp` ~46-48), `internal/db/backup.go` (`takenAt` ~73, `backupStamp` ~81, `BackupNameKind` ~89-91), `coverage-floors.txt`. Test: `internal/timefmt/timefmt_test.go`.

**Interfaces:** Produces `func ParseFileStamp(s string) (time.Time, error)`, UTC. It shares one unexported layout constant with `FileStamp`, so the two can't drift.

- [ ] **Step 1:** Failing test `TestFileStampRoundTrip`: `ParseFileStamp(FileStamp(t))` equals `t` truncated to the second, in UTC. `"20261313-000000"` and `""` are errors.
- [ ] **Step 2:** `go test ./internal/timefmt/`; FAIL.
- [ ] **Step 3:** Implement. `backup.go` formats and parses through `timefmt`, and `backupStamp` is gone. Append to `coverage-floors.txt`: `internal/workflow 85`, `internal/blobs 85`, `internal/logfile 85`, `internal/units 95`. If `make cover-check` measures any of them lower, set that floor 3 points under its measured figure.
- [ ] **Step 4:** `go test ./internal/timefmt/ ./internal/db/` and `make cover-check`; PASS.
- [ ] **Step 5:** Commit `Hygiene: snapshot names through timefmt, coverage floors for four packages (VAQ-205, VAQ-206)`.

### Task 5: Confirm fallback and the inbox's late refusal (VAQ-217, VAQ-219)

**Files:** Modify `internal/web/static/js/app.js`: the confirm `ok` handler (~466-494), and the decision-card IIFE (~1244-1321, the `afterRequest` listener and `settle`). Test: `internal/e2e/confirm_test.go`, `internal/e2e/inbox_test.go`.

- [ ] **Step 1: Failing e2e tests.**
  - `TestConfirmReplacedFormFallback`, with a confirm form whose submitter is named (inject the button by `eval` if no page has one). Open the confirm, then replace the form's part by hand with a copy.
    - With the same named button in the copy, Confirm posts.
    - Without it, Confirm shows the toast "That item changed; try again." and posts nothing (a request count of 0 for the form's action).
  - `TestInboxLateRefusalShows`: hold the card's `POST /inbox/{id}/answer` (`holdWhen`), trigger `vq:change` on `#inbox` so the card is replaced, and withdraw the decision through core so the answer is refused. Release. Assert the live card shows core's sentence in `[data-card-error]`. A second answer on another card then moves focus normally.
  - `TestInboxFailedAnswerClearsPending`: `failWhen` the answer POST with a 500. The card stays, an error toast shows, and a following answer moves focus.
- [ ] **Step 2:** `VQ_E2E_REQUIRE_CHROME=1 go test -tags e2e -run 'ConfirmReplaced|InboxLateRefusal|InboxFailedAnswer' ./internal/e2e/`; FAIL.
- [ ] **Step 3: Implement.**
  - Confirm: when the original submitter was named and no button in the replacement matches its name and value, toast "That item changed; try again." and return.
  - Cards: in `afterRequest`, when the request failed, set `pending = null` and toast the failure. When it was refused and the original card is no longer in the document, swap the response into the live `#decision-{id}` (`htmx.swap` with outerHTML), or toast the sentence when there's no live card. `pending` never stays set after a refused or failed answer.
- [ ] **Step 4:** Rerun; gate; full e2e, and `-count=5 -run TestInbox`. PASS.
- [ ] **Step 5:** Commit `Web: confirm refuses a replaced form without its button; a late inbox refusal still shows (VAQ-217, VAQ-219)`.

### Task 6: Search by key (VAQ-223)

**Files:** Modify `internal/search/search.go` (`Run` ~83). Create the query `SearchKeyHits` in `internal/db/queries/search_keys.sql` (or beside the board queries). Modify `internal/help/articles/search.md`. Test: `internal/search/key_test.go` (new), `internal/web/handlers/search_test.go`, an API test for `Vaquero-Total`.

**Interfaces:**
- Consumes `core.ParseTicketKey` (`core/keys.go:21`) to normalise `KEY-N` in any case with leading zeros.
- Produces the sqlc query `SearchKeyHits(project_key, number)` and `SearchNumberHits(number)`. Both return a `Hit`'s columns (ticket, project id, key, name and icon, status), and `SearchKeyHits` also matches `ticket_old_keys` by old project key and number.

- [ ] **Step 1: Failing tests (in `internal/search`).**
  - `TestRunFindsByKey`: "VAQ-2", "vaq-2" and "vaq-002" each give VAQ-2 as the first hit.
  - `TestRunFindsByOldKey`: after `MoveTicketToProject`, the old key gives the ticket under its new key.
  - `TestRunBareNumber`: "2" gives every non-archived project's ticket number 2 first, ordered by project key, and leaves out an archived project's.
  - `TestRunUnknownKeySearchesText`: "ZZZ-9" with no such project matches the text "ZZZ".
  - `TestRunKeyHitCountedOnce`: VAQ-2's own title holds "2". It appears once, first, and `Total` counts it once.
  - Handler and API: the search page lists the key hit first, and `Vaquero-Total` includes it.
- [ ] **Step 2:** `go test ./internal/search/ ./internal/web/handlers/ -run Search`; FAIL.
- [ ] **Step 3: Implement.**
  - When the trimmed query is a key or a bare number, `Run` reads the key hits first, then `SearchTickets` with `limit+len(keyHits)`, drops text rows whose ticket is a key hit, and cuts the list to `limit`.
  - `Total` is the text total plus the key hits that weren't among the text matches. Test overlap against all text matches, with one extra existence query per key hit (at most a few).
  - A key hit's snippet is the body's opening, as `SearchTickets`' fallback gives.
  - Explicit keys find tickets in archived projects too, as a URL does; bare numbers don't (ruling U-R5).
  - Help: one paragraph in `search.md` ("Type a ticket's key, such as VAQ-12, or its number…").
- [ ] **Step 4:** `make gen`; rerun; gate; e2e. PASS.
- [ ] **Step 5:** Commit `Search: a ticket key or number finds its ticket first (VAQ-223)`. Proposed CLAUDE.md wording, on the `internal/search` bullet: "a typed ticket key (any case, leading zeros, an old key) or a bare number lists those tickets first, then the text matches without them; `Total` counts each once (VAQ-223)".

### Task 7: WSL 2 (VAQ-115)

**Files:** Modify `internal/help/articles/installing-and-upgrading.md` (opening line ~7; a new `## On Windows` section between "Installing from a release archive" and "## Upgrading"), and `README.md:17`.

- [ ] **Step 1:** Write the section's five points from the ticket, checked against Microsoft's WSL documentation (cite it in the commit message, since no WSL is at hand):
  - Install with `wsl --install`.
  - Open http://localhost:7878 from a Windows browser.
  - Keep the data directory in the Linux file system, not under `/mnt/c`.
  - `brew services` needs `systemd=true` in `/etc/wsl.conf`, then `wsl --shutdown`.
  - Run `vaquero mcp` inside WSL for agents.

  Update the opening line and the README's platform line to say Windows runs it under WSL 2. The welcome article has no platform line, so nothing is added there (ruling U-R6).
- [ ] **Step 2:** `go test ./internal/help/`; PASS.
- [ ] **Step 3:** Commit `Docs: running Vaquero on Windows under WSL 2 (VAQ-115)`.

## Rulings in this plan (the controller's, for the owner to overrule)

- U-R1: VAQ-196 moved under VAQ-224 from VAQ-107, so one approval covers it.
- U-R2: VAQ-201's "approval answer form" became run T's decision cards. "You answer as the owner." goes under the ticket page's Decisions heading, workflow on only. `DecisionCard` stays untouched, because VAQ-222 rewrites it.
- U-R3: `--json` escapes DEL and C1 always, not only on a terminal. Decoded, it is exact; CLAUDE.md's `file` sentence changes with it.
- U-R4: the run lands before VAQ-222, so VAQ-196 and VAQ-219 go in first and VAQ-222 rebases onto them.
- U-R5: an explicit key finds a ticket in an archived project; a bare number lists non-archived projects only.
- U-R6: the welcome article gets no platform line, since it has none to change.

## Finish

Whole-branch review on the most capable model, then one fix wave, then the controller applies the CLAUDE.md wording. Gate, `make ci` and `VQ_E2E_REQUIRE_CHROME=1 make e2e` on the head. Then ask the merge approval on VAQ-224 and stop.
