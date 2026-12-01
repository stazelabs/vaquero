# Workflow settings

Vaquero's own workflow settings, read by the workflow prompts from main. The rules behind them are in CLAUDE.md (Commands and Hard invariants); when they change, change this file in the same commit.

## Gate

```
make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test
```

This is the full gate: run it once per run (or sweep), after the last change and before asking for the merge approval, together with `VQ_E2E_REQUIRE_CHROME=1 make e2e` when the run changed a page, a template, CSS or app.js (it fails when Chrome is missing instead of skipping). The per-task check, before every commit that touches Go, SQL, templ or CSS, is `make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test-changed`: it tests the packages changed against main and every package that imports them, and runs `make e2e` itself when a template, CSS or app.js changed. In a new worktree, `make gen` installs the npm packages itself (`make deps`: `npm ci --ignore-scripts`) when node_modules is missing or older than package-lock.json; offline, it stops with one line naming `npm ci`. Before a release, run `make ci`, which adds the coverage floors. The generated files are committed: `make gen` must leave `git diff --exit-code` clean.

A change to a handler's Go that alters what a page does triggers no e2e under `make test-changed` (only templates, CSS, app.js and the browser tests do): run `make e2e` yourself for it.

## Branches

- Ticket: `{key}-{number}-{slug}`
- Epic: `{run}`

## Commits

- Subject: `{Area}: {summary} ({ticket})`

## Merge

merge

- CI: `ci.yml`

## Hard stops

- Pushing main or any branch but a run's own, creating a tag or cutting a release. A run's own branch is pushed for its CI run before the merge approval (the Merge section's CI item), as part of the run.
- Pointing a dev build, test or server at port 7878 or at the owner's data directory.
- Adding a push, pull_request or pull_request_target trigger to a GitHub workflow.
- Editing, regenerating or deleting a released version's upgrade fixture in testdata/upgrade.

## Audits

| Audit | Merged runs | Days |
|---|---|---|
| qa | 3 | 7 |
| hygiene | 5 | 14 |
| continuity | 5 | 14 |
| docs | 5 | 14 |
