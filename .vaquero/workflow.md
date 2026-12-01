# Workflow settings

Vaquero's own workflow settings, read by the workflow prompts from main. The rules behind them are in CLAUDE.md (Commands and Hard invariants); when they change, change this file in the same commit.

## Gate

```
make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test
```

Run it before every commit that touches Go, SQL, templ or CSS, not only before the merge. A change to a page, a template, CSS or app.js also runs `VQ_E2E_REQUIRE_CHROME=1 make e2e` before its last commit, which fails when Chrome is missing instead of skipping. In a new worktree, `make gen` installs the npm packages itself (`make deps`: `npm ci --ignore-scripts`) when node_modules is missing or older than package-lock.json; offline, it stops with one line naming `npm ci`. Before a release, run `make ci`, which adds the coverage floors. The generated files are committed: `make gen` must leave `git diff --exit-code` clean.

## Branches

- Ticket: `{key}-{number}-{slug}`
- Epic: `{run}`

## Commits

- Subject: `{Area}: {summary} ({ticket})`

## Merge

merge

## Hard stops

- Pushing a branch, creating a tag or cutting a release.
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
