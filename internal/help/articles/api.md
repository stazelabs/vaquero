---
title: The API
section: api-and-agents
summary: The HTTP API at /api/v1 that the command line, scripts and agents use: endpoints, requests, answers and errors.
order: 1
---
Everything the pages and the command line do goes through this API. It speaks JSON over HTTP at `/api/v1` on the server, `http://127.0.0.1:7878/api/v1` on this machine by default.

## Signing requests

Send an API token in every request:

    curl -H "Authorization: Bearer vq_..." http://127.0.0.1:7878/api/v1/me

Make tokens on the Admin page or with `vaquero token new`; see [API tokens](/help/api-tokens). A missing, unknown or revoked token gets `401` with code `unauthorized`, the same answer for every reason.

On this machine, a request made with your token can act as an agent by naming it in a `Vaquero-Agent` header; the agent is created the first time its name is used, and its comments, edits and claims are recorded under that name. Agent names are 1 to 80 letters, digits, spaces, dots, dashes or underscores; any other name gets `400` with code `bad_request`. A token that belongs to an agent always acts as that agent, whatever the header says.

## Where a change came from

Every change records where it came from, as the caller reports it, in the event's `meta`: `surface` (`web`, `cli`, `api` or `mcp`), and, when sent, `client` (the `Vaquero-Client` header; the command line sends `vaquero-cli/VERSION`), `harness` (`Vaquero-Harness`, the coding agent's name and version), `model` (`Vaquero-Model`) and `run` (`Vaquero-Run`). Each value is cut to 80 characters, and one not sent is left out. They are recorded as reported, never checked, and never decide who made the change: the token and `Vaquero-Agent` do. Changes Vaquero makes on its own, such as a claim lapsing or the local token minted at boot, carry no `meta`, and neither do older changes.

## Conventions

- Projects are named by key (`VAQ`), tickets by key (`VAQ-12`), in any case.
- Statuses, assignees and milestones are sent and returned by name; names match in any case within the ticket's project. Names are returned as shown: the owner's [display name](/help/your-profile) when one is set. An assignee may be sent as either Owner or the display name.
- Priorities are numbers: 0 none, 1 urgent, 2 high, 3 medium, 4 low.
- Times are text in UTC, such as `2026-11-19T14:05:00.000Z`.
- A request body is one JSON object; unknown fields are refused, and bodies over 1 MiB get `413` (an upload may be 10 MB).
- Every answer carries `Vaquero-Version` (the server's version) and `Vaquero-Min-Client` (the oldest command line it works with).
- Lists take `limit` (most endpoints allow up to 500).

## Reading

| Request | Answer |
|---|---|
| `GET /api/v1/me` | The actor the token belongs to: `{"actor": {"name", "kind", "display_name", "shown_name"}, "version"}`. `name` is the account's name (Owner, or the agent's), `display_name` the owner's [display name](/help/your-profile) (`""` for none) and `shown_name` what answers and pages show |
| `GET /api/v1/projects` | Every project, with `open_count` and `icon` |
| `GET /api/v1/projects/{key}` | One project, with `workflow` (whether the [agent workflow](/help/agent-workflow) is on), `tier_map`, the [tier map](/help/agent-workflow#the-tier-map) in use: the project's own, else the default, and `links`, its [project links](/help/projects-and-tickets#project-links) as `[{"id", "kind", "direction", "key", "name"}]`: `kind` is `depends on` or `relates`, `direction` is `out` (this project depends on or relates to `key`) or `in` (`key` depends on or relates to this one). `GET /api/v1/projects` carries `links` too. A project with a [repository](/help/repositories) also has `repo`: `{"path", "main_branch", "remote", "remote_url", "fetch_minutes", "last_fetch_at"?, "available", "last_fetch_error"?, "last_fetch_error_at"?}`, `remote_url` without any credentials, `available` false when git is missing or the repo can't be opened, and `last_fetch_error` git's first line from this server's last fetch when it failed; a project without one has no `repo` |
| `GET /api/v1/projects/{key}/brief` | The project's [brief](/help/briefs): `project`, `revision`, `body`, `updated_by` and `updated_at`; `404` when it has none. `?revision=N` reads an earlier revision in the same shape, `updated_by` and `updated_at` being who wrote that revision and when (`404` when there is no such revision, `422` when `N` isn't a number of 1 or more) |
| `GET /api/v1/projects/{key}/statuses` | Its statuses in board order, each with its `category`, `position` and `ticket_count` |
| `GET /api/v1/projects/{key}/milestones` | Its milestones, with `done` and `total` counts |
| `GET /api/v1/projects/{key}/tags` | The tags its tickets carry, by name, each with its `ticket_count` (this project's tickets only) |
| `GET /api/v1/projects/{key}/tickets` | Its tickets: filter with `status`, `open=1`, `tag`, `priority`, `mine=1`, `agents=1`, `milestone` (a name, or `none`), `assignee` (a name), `category` (`backlog`, `todo`, `in_progress`, `in_review`, `done` or `cancelled`); an unknown name or category is `422` |
| `GET /api/v1/tickets/{ticket}` | One ticket with `body`, `criteria` (`{"done", "total"}`: its [acceptance criteria](/help/criteria) met or waived, and in all; left out when it has none, and given on list summaries too), `tier` and `model` (left out when unset), `sub_tickets` (each the same summary a ticket list gives), `links`, `comments`, `attachments` and `references` (the ticket's [references](/help/repositories#references), left out when it has none) |
| `GET /api/v1/tickets/{ticket}/criteria` | The ticket's [acceptance criteria](/help/criteria), by number: `[{"number", "key", "text", "form", "state", "evidence": [{"kind", "target", "by", "at", "checked", "check"?}], "updated_by", "updated_at"}]`. `form` is `line` or `gwt`; `state` is `open`, `met` or `waived`; `check` says why a piece of evidence isn't checked ("Not on main yet.", "No repository set.", "Not approved yet.", "Its decision is in another project."). Checking tests and commits reads the repository: `503` with `Retry-After` when it is busy (never without a repository set) |
| `GET /api/v1/tickets/{ticket}/attachments` | The ticket's files, oldest first |
| `GET /api/v1/tickets/{ticket}/commits` | The commits on the main branch that name the ticket (see [Commits](/help/repositories#reading-files-and-commits)): `{"commits": [{"hash", "short", "subject", "author", "at"}], "diffstat": {"added", "removed", "files"}, "released"?}`, newest first, at most 50, including those made under a key the ticket had before it moved; `released` is the first version tag that contains the newest. `409` with `no_repo` when the project has no repository, `no_git` when git isn't installed, `repo_unreadable` when the repository can't be read |
| `GET /api/v1/projects/{key}/files/{path}` | A file in the project's repository at the main branch, or at `at` (a branch, tag or commit hash): `{"path", "at", "blob", "size", "text"?, "too_large", "binary"?, "markdown"}`. `text` is left out when the file is over 512 KiB (`too_large`) or isn't text (`binary`); `markdown` says the page renders it as Markdown. A path or revision Vaquero won't pass to git (`..`, a leading `-`, `HEAD@{1}` and the like) is `422`; a missing file or revision `404`; no repository or git the same `409`s as commits |
| `GET /api/v1/projects/{key}/repo/status` | The repository as of its last fetch, read without any network: `{"main": {"ahead", "behind", "tracked"}, "unpushed_branches": [{"name", "ahead", "behind", "tracked"}], "last_fetch_at"?}`. `main` compares the main branch with the remote's (`tracked` false when the remote has none); `unpushed_branches` lists local branches the remote doesn't have or that are ahead of it, at most 50 (of the first 100 branches by name). The same `409`s as commits. `last_fetch_error` (with `last_fetch_error_at`) says why this server's last fetch failed, until one succeeds. |
| `POST /api/v1/projects/{key}/repo/fetch` | Fetch the remote now, the one request that contacts a remote. Answers 200 with `{"last_fetch_at", "error"?}` when the fetch ran, even if it failed (`error` is git's first line); 409 `no_repo`, `no_git` or `no_remote` when there was nothing to fetch. Two requests at once share one fetch, and a fetch writes no event. |
| `GET /api/v1/tickets/{ticket}/plan` | The ticket's [plan](/help/agent-workflow#plans): `ticket`, `revision`, `body`, `updated_by` and `updated_at`; `404` when it has none |
| `GET /api/v1/tickets/{ticket}/plan/revisions/{n}` | Revision `n` of the plan, the current one included, in the same shape: `updated_by` and `updated_at` are who wrote that revision and when |
| `GET /api/v1/attachments/{id}` | A file's bytes, served the way [the page serves them](/help/attachments#how-files-are-served) |
| `GET /api/v1/search` | Search with `q`; each hit has a `snippet` with `[` and `]` around the matched words; a ticket found by its title alone has the start of its description, unmarked, or an empty snippet. At most `limit` hits (50 unless you ask, up to 500), best first; the answer's `Vaquero-Total` header is how many tickets matched in all |
| `GET /api/v1/export` | Everything, as a `.tar.gz` download (`application/gzip`); the owner's token only, `403` for anyone else, including an agent acting through it. `HEAD` makes the same checks and sends no body. See [Your data and backups](/help/data-and-backups#exporting-everything) |
| `POST /api/v1/backups/snapshot` | `{"kind": "preimport"}`: save a [snapshot](/help/data-and-backups#backups) of the database now, before an import writes anything (`vaquero import linear --team` calls it), and keep the newest seven of that kind; the answer is `201` with `{"name", "kind", "size"}`. `preimport` is the only kind it takes (`422` for any other). The owner's token only, `403` for anyone else, including an agent acting through it; `507` with `low_space` when the disk hasn't room. It writes no event, and no MCP tool calls it |
| `GET /api/v1/events` | Changes, oldest first: `after=SEQ` for those after a sequence number (poll with the last `seq` you saw), or `newest=N` for the newest N. Reordering a card within its column is left out, though it still advances `seq`. Filters (each is a `422` naming its field when it means nothing): `project=KEY`; `who=owner` (people), `agents` or `agent:NAME`; `kind=GROUP`, repeatable (`tickets`, `comments`, `work-log`, `attachments`, `links`, `claims`, `decisions`, `runs`, `sessions`, `settings`, `access`, `reorders`; the last is the only way to list reorders); `ticket=KEY`, a ticket's whole history from every project (an old key works, and it wins over `project`); `from=YYYY-MM-DD` and `to=YYYY-MM-DD`, UTC days, inclusive. `before=SEQ` gives the page just below SEQ (not with `after`). With filters the answer is still oldest first, at most `limit` (100 by default) events, and `Vaquero-More: true` says more match in the direction read (older for `before` and `newest`, newer for `after`); to read back through history, call again with `before` set to the lowest `seq` until an answer is empty. A description edit's text is not included; its payload has `"body_diff": true` when the ticket page can show the diff. A plan's events (`plan.created`, `plan.revised`) carry only its `revision`, never its text, and so do a brief's (`brief.created`, `brief.revised`, project events). The raw `payload` keeps the identity name (an assignee change shows "Owner" even when you've set a display name), while every other answer shows the display name. Each event's `meta` says where it came from (see [Where a change came from](#where-a-change-came-from)), left out when it has none. Each event's `text` is its sentence, as the activity page has it, naming a link's target by its current key, or "a deleted ticket". The answer's `Vaquero-Seq` header is the newest sequence number: when an `after=` answer is empty (it held only reorders, or nothing), continue from `Vaquero-Seq` |

A project's `icon` is `{"kind"}`: `monogram` (its two letters), `glyph` with `glyph` naming it, or `image` with `url`, the address of the image on the server (`/p/{key}/icon`). See [Project icons](/help/projects-and-tickets#project-icons).

An attachment has `id`, `name`, `content_type`, `size`, `uploaded_by`, `created_at` and `url`, the address of its bytes on the server (put it after the server's address, or use `GET /api/v1/attachments/{id}`).

A ticket in a list has `key`, `title`, `status`, `category`, `priority`, `assignee`, `tags`, `ready` and `version`. `ready` means the same as on [the board](/help/the-board#ready-tickets). In a project with the [agent workflow](/help/agent-workflow) on, it also has `tier`, and a todo ticket's has `readiness`, `{"ready", "reasons", "action", "epic"}`, with `files` when it has repo files; a ticket's own answer has `readiness` whatever its status. `ready` then needs both the board's rule and `readiness` (see [Readiness](/help/agent-workflow#readiness)).

## Writing

| Request | Body |
|---|---|
| `POST /api/v1/projects` | `{"key", "name", "description"}` |
| `PATCH /api/v1/projects/{key}` | Any of `{"name", "description", "workflow", "tier_map", "icon", "repo_path", "main_branch", "remote", "fetch_minutes"}`: the [repository](/help/repositories) fields `repo_path` (absolute; `""` clears it), `main_branch` and `remote` are the owner's alone, and `fetch_minutes` is 0 or 5 to 1440; `workflow` is `true` or `false`; `tier_map` is an object, harness to tier to model, that replaces the [tier map](/help/agent-workflow#the-tier-map), or `null` for the default; `icon` is `{"kind": "monogram"}`, `{"kind": "glyph", "glyph": "rocket"}` (a name from [the list](/help/projects-and-tickets#project-icons)), or `{"kind": "image"}` for the image already uploaded |
| `PUT /api/v1/projects/{key}/icon` | A multipart form with a PNG, JPEG or WebP image in a part named `file`; it becomes the project's icon, and the answer is the project. Up to 256 KB: more is `413`, and another type (SVG included) is `422` |
| `DELETE /api/v1/projects/{key}/icon` | Remove the uploaded icon image. If the project was showing it, it shows its monogram instead. The answer is the project; with no image stored nothing changes |
| `POST /api/v1/projects/{key}/key` | `{"key"}`, the new key |
| `POST /api/v1/projects/{key}/links` | `{"kind", "project"}`: `depends on` (or `depends-on`) or `relates`, and the other project's key. Answers `201` with the link as this project sees it |
| `DELETE /api/v1/projects/{key}/links/{id}` | Nothing; removes a link of the project's, from either end. Answers `204` |
| `POST /api/v1/projects/{key}/statuses` | `{"name", "category", "before", "after"}`: `before` or `after` names a status to put it next to; without one it goes after the last status of its category. Answers `201` with the status |
| `PATCH /api/v1/projects/{key}/statuses/{name}` | `{"name"}`, the new name; a status's category never changes. Answers with the status |
| `POST /api/v1/projects/{key}/statuses/{name}/move` | `{"before"}` or `{"after"}`: another status's name; the status moves there in one step. Answers with the status and its new `position` |
| `DELETE /api/v1/projects/{key}/statuses/{name}` | Nothing; a status no ticket uses, and not the last of its category. Answers `204` |
| `PATCH /api/v1/projects/{key}/tags/{name}` | `{"name", "merge"}`: renames the tag on this project's tickets (other projects keep it). A name another of the project's tags has is a merge, refused with `409` naming that tag in `message` and in `current` unless you send `"merge": true`. Answers with the tag the tickets now carry |
| `DELETE /api/v1/projects/{key}/tags/{name}` | Nothing; takes the tag off every ticket in the project. Answers `204` |
| `GET /api/v1/projects/{key}/runs` | The project's [runs](/help/runs), unmerged first, newest first: `{"runs": [{name, project, branch, state, tickets, head, note, git_problem, created_by, created_at}]}`. `state` is `working`, `in_review`, `merged` or `released`; `tickets` each have `key`, `title`, `status`, `tier` and `models` (the models their events report since the run was made). Git is read within 5 seconds; when it can't be, `git_problem` says why ("Can't check the branch: why.") and the state is what the database shows |
| `POST /api/v1/projects/{key}/runs` | `{"name", "branch", "tickets"}`: only `name` is required (lower-case letters, digits and hyphens, at most 40; any case is taken); `branch` defaults to the name. Answers `201` with the run, made by you or the agent you act as. Joining moves a Backlog or Todo ticket to In progress |
| `GET /api/v1/projects/{key}/runs/{name}` | One run, with `decisions`, the ids of every decision naming it. The name matches in any case; an unknown run is `404` |
| `PATCH /api/v1/projects/{key}/runs/{name}` | Any of `{"add", "remove", "branch"}` (ticket keys; a branch): only what is sent changes, and a change that changes nothing writes nothing. Answers with the run. Refused with `422` once the run is merged, while a merge approval on it is open, and while an Approve on it waits for the merge with the approved commit still on the branch or in main |
| `DELETE /api/v1/projects/{key}/runs/{name}` | Nothing; removes an unmerged run, leaving its tickets where they are. `422` for a merged run, for one with an open merge approval and for one approved and not yet merged while the approved commit is still on its branch or in main. Answers `204` |
| `GET /api/v1/projects/{key}/audits` | The project's [audits](/help/agent-workflow#audits): `{"kinds": [{kind, last, days_since, runs_merged_since}]}`, the four kinds (`qa`, `hygiene`, `continuity`, `docs`) in that order. `last` is the newest record `{id, project, kind, at, by, commit, note, tickets}` (`tickets` are keys now) or `null`; `days_since` (whole UTC days) and `runs_merged_since` (the project's runs merged after it) are left out for a kind that never ran. `kind=K` adds `history`, that kind's records newest first, at most `limit` (1 to 100, default 20); an unknown kind or limit is `422` naming its field |
| `POST /api/v1/projects/{key}/audits` | `{"kind", "commit", "note", "tickets"}`: record that an audit ran; only `kind` is required (any case). `commit` is 7 to 64 hexadecimal characters, `note` at most 500 characters, `tickets` at most 100 keys in the project (an old key works). Any actor may record, with the workflow on or off. Answers `201` with the record, `by` naming you or the agent you act as |
| `POST /api/v1/projects/{key}/milestones` | `{"name", "description", "due_on"}`; only `name` is required, and `due_on` looks like `2026-12-31`. Answers `201` with the milestone |
| `PATCH /api/v1/projects/{key}/milestones/{name}` | Any of `{"name", "description", "due_on"}`; `"due_on": ""` clears the date. Answers with the milestone |
| `POST /api/v1/projects/{key}/milestones/{name}/close` | Nothing; closes the milestone and answers with it |
| `POST /api/v1/projects/{key}/milestones/{name}/reopen` | Nothing; opens it again and answers with it |
| `POST /api/v1/projects/{key}/tickets` | `{"title", "body", "status", "priority", "assignee", "parent", "milestone", "tags", "tier", "model"}`; only `title` is required. `tier` is `design`, `light`, `standard` or `heavy`, `model` an exact model id (at most 80 characters); `""` clears either. `number` keeps a number from another tracker, as `vaquero import linear` does. Only the owner, acting directly, sends it (an agent's is `422`), and it is at most 1,000,000,000 and above every number the project has given (else `422`). Numbering goes on after it, and the project's `next_number` says where numbering is |
| `PATCH /api/v1/tickets/{ticket}` | Any of the ticket fields, plus `add_tags`, `remove_tags` and `version` |
| `POST /api/v1/tickets/bulk` | `{"items": [...]}`: move to another project, claim, renew (heartbeat), update, mark criteria of, comment on, move and unclaim up to 100 tickets in one call; see [Bulk changes](#bulk-changes) |
| `POST /api/v1/tickets/{ticket}/move` | `{"status", "before", "after"}`: a status and, optionally, the keys of the cards to land between (a key that names no ticket is refused). A move to an in-review or done status with acceptance criteria open carries `warning`, such as `"2 of 5 acceptance criteria aren't met."`, after any claim's; so do a `PATCH` that changes the status, `move-to` and a bulk `move` |
| `POST /api/v1/tickets/{ticket}/criteria/{n}` | `{"state", "evidence": [{"kind", "target"}], "note"}`: change an [acceptance criterion](/help/criteria), `{n}` being `3` or `AC-3`. `met` needs evidence (`test` as `path:Name`, `commit`, `review` as a decision id, or `note`) or a `note`, kept as note evidence; `open` is for the owner or the agent that marked it; `waived` is the owner's, acting directly, with a `note`. Answers with the criterion, its evidence checked; `404` "No criterion AC-9 on VAQ-12." for one the ticket hasn't got |
| `POST /api/v1/tickets/{ticket}/move-to` | `{"project", "version"}`: move the ticket, with its sub-tickets, to the project of that key; `version` is optional. Answers with the ticket under its new key; see [Moving a ticket to another project](/help/projects-and-tickets#moving-a-ticket-to-another-project) |
| `POST /api/v1/tickets/{ticket}/comments` | `{"body"}` |
| `GET /api/v1/tickets/{ticket}/work-log` | A ticket's [work log](/help/agents-and-claims#the-work-log), newest first: `{"entries": [{id, ticket, author, body, at, next}]}`, `next` true on a [next line](/help/briefs#the-next-line) (left out otherwise); `?limit=` 1 to 200, default 50. An old key answers under the key now |
| `POST /api/v1/tickets/{ticket}/work-log` | `{"body"}` (1 to 4,000 characters), with `"next": true` for the ticket's next line; answers 201 with the entry, and a `warning` when someone else holds a live claim |
| `PUT /api/v1/tickets/{ticket}/plan` | `{"body", "revision"}`: the whole plan, in Markdown (at most 200,000 characters). Leave out `revision` to write a ticket's first plan (`0` is `422`); to revise it, send the revision you read. The body limit is 1 MiB, as for every request. A stale or missing revision on a ticket that has a plan is `409` with the plan as it is now in `current`. Answers with the plan; saving the same text changes nothing |
| `PUT /api/v1/projects/{key}/brief` | `{"body", "revision"}`: the project's whole [brief](/help/briefs), in Markdown (at most 200,000 characters). Leave out `revision` to write its first brief (`0` is `422`); to revise it, send the revision you read. A stale or missing revision on a project that has a brief is `409` with the brief as it is now in `current`. Answers with the brief; saving the same text changes nothing |
| `PATCH /api/v1/comments/{id}` | `{"body"}`; your own comments only |
| `DELETE /api/v1/comments/{id}` | Nothing; your own comments only |
| `POST /api/v1/tickets/{ticket}/attachments` | A multipart form with the file in a part named `file`; answers `201` with the attachment. Up to 10 MB: more is `413` |
| `DELETE /api/v1/attachments/{id}` | Nothing; the person who attached it, or the owner |
| `POST /api/v1/tickets/{ticket}/refs` | `{"kind", "target", "anchor"?, "label"?}`: a [reference](/help/repositories#references). `kind` is `requirement`, `design`, `plan`, `spec` or `other`; `target` is a repo path (the project needs a repository) or an http or https URL. Answers `201` with `{"id", "kind", "target", "anchor"?, "label"?}` |
| `DELETE /api/v1/tickets/{ticket}/refs/{id}` | Nothing; removes one of the ticket's references. Answers `204` |
| `POST /api/v1/tickets/{ticket}/links` | `{"kind", "to"}`: `blocks`, `relates` or `duplicates`, and the other ticket's key |
| `DELETE /api/v1/links/{id}` | Nothing |
| `GET /api/v1/tokens` | Every token, without its secret |
| `POST /api/v1/tokens` | `{"name"}`; the answer holds the token, shown this once |
| `POST /api/v1/tokens/{prefix}/revoke` | Nothing; revokes the token with that prefix |

Statuses, milestones and tags are named in the path, and statuses in `before` and `after`, in any case. A name in the path that matches nothing is `404`, like any other missing resource; a name in `before` or `after` that matches nothing is `422` naming the field. A status's `category` is one of `backlog`, `todo`, `in_progress`, `in_review`, `done` and `cancelled` (`in progress` works too). Each change is recorded in the history as yours, or the agent's when you act as one.

A `PATCH` changes only the fields it sends. Send `"assignee": ""` (or `"milestone"`, `"parent"`) to clear one; `"tags"` replaces the whole list, while `add_tags` and `remove_tags` change it one tag at a time.

## Your profile

The owner's [profile](/help/your-profile): the display name every answer shows, and the avatar. Only the owner, not an agent acting through the `Vaquero-Agent` header or MCP, changes it; an agent gets `422`.

| Request | Body |
|---|---|
| `PUT /api/v1/me/password` | `{"password"}`: the owner's password for hosted mode, at least 12 characters; the answer is `204`. Only the local token on the machine Vaquero runs on may call it, the one in the data directory's `token` file: a token made on the Admin page, a request naming an agent in `Vaquero-Agent` and MCP are refused with `422` and the password stays as it was. It signs every signed-in browser out |
| `GET /api/v1/profile` | No body. The answer is `{"name", "display_name", "shown_name", "avatar"}`: `name` is the account's name, Owner; `display_name` what was chosen (`""` for none); `shown_name` what answers and pages show; `avatar` is `{"url", "etag"}`, or `null` while the initials show |
| `PATCH /api/v1/profile` | `{"display_name"}`: up to 80 characters, no line breaks or control characters, and not a name an agent has (in any case); `""` shows Owner again. The answer is the profile |
| `PUT /api/v1/profile/avatar` | A multipart form with a PNG, JPEG or WebP image in a part named `file`; it becomes the avatar, and the answer is the profile. Up to 256 KB: more is `413`, and another type (SVG and GIF included) is `422` |
| `DELETE /api/v1/profile/avatar` | No body. Remove the avatar, so the initials show again; the answer is the profile. With none stored nothing changes |

## Short answers

A ticket update, a move, a new comment, a claim, a heartbeat and an unclaim each answer with the whole ticket (a new comment answers with the comment). Add `?view=summary` to get only the ticket's state instead: `key`, `status`, `category`, `version`, and `assignee`, `claimed_by` and `claim_expires_at` when they are set, plus the new comment's `id` for a comment. `?view=full` is the default; any other view is `422` and nothing is written. When someone other than you holds a claim on the ticket, each of these answers (and each item of a bulk update, a new link, an edited comment and an uploaded attachment) also carries `warning`, such as `"Claimed by builder until 12:15 UTC."`; the write still went through ([claims are advisory](/help/agents-and-claims#claims-are-advisory)). A new or edited comment's answer also names the ticket's `claimed_by` and `claim_expires_at` while a claim is held.

    POST /api/v1/tickets/VAQ-12/move?view=summary
    {"key": "VAQ-12", "status": "In review", "category": "in_review", "version": 7, "assignee": "builder"}

## Claiming work

Agents take work from the ready queue and hold it with a claim that expires unless renewed; [Agents and claims](/help/agents-and-claims) explains the rules. Each answer is the ticket, with `claimed_by` and `claim_expires_at` while a claim is held. A claim that can't be made or kept is `422` with a message naming why, such as who holds it and until when.

| Request | Body or query |
|---|---|
| `GET /api/v1/ready` | Ready tickets, urgent first, then high, medium, low and no priority, each in board order: `project=KEY` for one project, `limit=N` (default 50), `work=build` (the default) or `work=plan` (the tickets that need a plan, oldest change first; any other value is `422`). In a project with the agent workflow on, only tickets that pass [readiness](/help/agent-workflow#readiness). Each is a list summary; with `work=build`, it has `criteria` when the ticket has acceptance criteria |
| `POST /api/v1/tickets/{ticket}/claim` | `{"lease_minutes"}`, optional: 1 to 120, default 15. Assigns the ticket to you and moves a backlog or todo ticket to the first in-progress status; claiming your own claim again renews it. When the [session](#agent-sessions) the claim is made in shares its worktree, or its branch of the repository, with another live session, `warning` says so for each: "codex also works on branch main in /src/v; ask the owner whether to continue." |
| `POST /api/v1/tickets/{ticket}/heartbeat` | `{"lease_minutes"}`, optional: extends your claim from now |
| `POST /api/v1/tickets/{ticket}/unclaim` | Nothing; gives up your claim, keeping the status and assignee |

## Agent sessions

A session is one coding agent at work: `vaquero mcp` registers it when the agent starts, touches it while it runs and ends it when the agent stops ([Agent sessions](/help/agents-and-claims#agent-sessions) explains them). A session belongs to the actor that started it; a session not touched for 2 minutes lapses, and the next check (every 30 seconds) ends it, so it ends about 2 minutes after it was last seen.

A request joins a session by sending its id in `Vaquero-Session`, or, on this machine, its process's ancestors in `Vaquero-Ancestors` (process ids, nearest first, comma-separated, at most 64): the session is the acting actor's live session whose agent process is the nearest of them. A header naming another actor's session, an ended one, or nothing live is ignored. A change made in a session records the session's name in its `meta` as `session` and its id as `session_id` (a name is used again once its session ends; the id never is), and a claim made in one names it.

| Request | Body or query |
|---|---|
| `GET /api/v1/sessions` | The live sessions, oldest first, each with `id`, `name` (the agent's name, then `claude-2` and so on while another live session holds it), `actor`, `harness`, `model`, `worktree`, `branch`, `project` (the project whose repository is the session's, or `null`), `started_at`, `seen_at`, `ended_at`, `waiting` (`input`, `permission`, `decision` or empty), `waiting_on` (decision ids), `doing`, `claims` (the keys of the tickets claimed in it), `shared_with` (the other live sessions in its worktree, or on its branch of the same repository; sessions under one agent process count as one) and `current` (`true` on the request's own session). `all=1` adds the sessions that ended in the last day |
| `POST /api/v1/sessions` | `{"harness", "model", "harness_pid", "worktree", "repo_root", "branch"}`, each optional: starts a session acting as you. `201` with `{"session": {...}, "shared": [{"session", "branch", "worktree"}]}`, the other live sessions sharing its worktree or branch |
| `POST /api/v1/sessions/{id}/touch` | `{"waiting", "waiting_on", "doing", "branch", "active"}`, each optional: a sign of life, with what the session waits on and is doing (`doing` at most 120 characters), the branch it is on now, and `active: true` when it just did something, such as a tool call (a plain touch is not activity). The id `current` is the request's own session; outside one it is `422` with code `no_session`. A session that ended or lapsed is `404`: start a new one. A touch records no change in the history |
| `DELETE /api/v1/sessions/{id}` | Ends the session; `204`, also when it had ended already |
| `POST /api/v1/sessions/hook` | A coding agent's hook input, as its hooks send it, with `Vaquero-Ancestors`; always `200` with `{"matched", "context"}`. `vaquero session hook` sends it; see [Session hooks](/help/agents-and-claims#session-hooks). Without `Vaquero-Ancestors`, `SessionStart` gets no `context`, since the sender's own session can't be told apart |

## Decisions

A [decision](/help/agent-workflow#decisions) is a question for the owner, a ruling an agent made, or an approval of a plan, a merge or a release. Only the owner answers one. A request acting as an agent (your token with `Vaquero-Agent`) that answers is relaying the owner's answer, given in conversation: it must quote the owner in `words`, or it is `422` on `words`. Without the header, the owner answers directly, and `words` is refused; a direct answer comes from the command line or the API, never through MCP, where an answer is always relayed by the agent `vaquero mcp --agent NAME` names.

| Request | Body or query |
|---|---|
| `POST /api/v1/decisions` | `{"project", "kind", "question", "tickets", "subject", "options", "recommended", "recommendation", "why", "run", "runs", "tag", "answer", "basis", "source"}`: `basis` `assumed` asks a question as an assumption (no `options`; it gets one, `Confirm`), `basis` `found` records a ruling as a decision found elsewhere and needs `source`, where it was found (one line, at most 500 characters); `source` is optional with `assumed` and refused without a basis, and an approval takes neither, each a `422` naming its field. A decision carries `basis` and `source` when it has them. `kind` is `question`, `approval` (with `subject` `plan`, `merge` or `release`) or `ruling`. `tickets` are keys in the project (a plan approval names at least one; leave them out for a project-level decision). `options` are `{"label", "tradeoff"}`, up to 10; an approval's must include one labelled `Approve` (any case), the only option that approves, or it is `422`, and an approval with none offers `Approve` and `Request changes`. `recommended` is the label of the option you recommend (any case; stored as the option spells it; `422` when it is not one of the options, and a ruling takes none), and `recommendation` says why. A merge approval needs `run`, the run to merge (any case, in the project), and covers all of the run's open tickets: leave `tickets` out, as any other list is `422` "A merge approval covers all of run-w's open tickets; leave the tickets out." Vaquero pins the run's branch head as `head`, and an Approve is refused if the branch moved since ("run-w's branch moved since this was asked; ask again."). A release approval needs `tag`, its version (such as `v0.1.11`), and `runs`, 1 to 50 merged runs it covers, which it pins; an unmerged one is `422` "run-q isn't merged." A ruling is recorded already answered by you: send `answer` as `{"option"}` or `{"text"}`, with an optional `"note"`; other kinds take no `answer`. Answers `201` with the decision |
| `GET /api/v1/decisions` | Newest first: `project=KEY`, `state` (`open`, `answered`, `withdrawn` or `held`, the answers on hold), `kind`, `ticket=KEY`, `run=NAME` (with `project`: the decisions naming that run), `limit=N` (default 100, at most 500); an unknown one is `422` |
| `GET /api/v1/decisions/{id}` | One decision |
| `GET /api/v1/projects/{key}/stopped` | [Where the project stopped](/help/briefs#where-it-stopped), from stored facts: `{"project", "at", "last_event", "idle", "in_progress", "next", "questions", "first_questions", "assumed", "runs", "git_note"}`. `idle` is true when no event came for three days. `in_progress` is the in-progress tickets `{"key", "title", "last", "next_line"}`, each line `{"text", "by", "at"}` (left out for none); `next` the first three ready tickets; `questions` counts the open questions, assumptions left out, and `first_questions` lists the oldest three `{"id", "question"}`; `assumed` counts the unconfirmed assumptions. `runs` is the unmerged runs `{"name", "branch", "commits_past_main", "counted_at", "problem", "head", "head_at"}`: the count when the server has the project's repository, else the head the run's merge approval recorded and when. When the repository is busy or can't be read the counts are left out and `git_note` says why |
| `GET /api/v1/projects/{key}/trail` | The project's [trail](/help/briefs#the-trail), oldest first: entries `{"kind", "at", "decision", "decision_kind", "subject", "tickets", "question", "answer", "basis", "source", "asked_by", "answered_by", "relayed_by"}` for decisions and `{"kind": "brief", "at", "revision", "by"}` for the brief's revisions. `kind` is `decided` (answered by a person, or a ruling with `basis` `found`), `called` (a ruling an agent made, not overruled), `assumed` (an assumption not yet answered; it has no `answer`) or `brief`; `at` is when it was answered, or asked while open. `kind=decided`, `called` or `assumed` shows one kind alone, without the brief; any other is `422`. `limit=N` keeps the newest N (500 at most and by default) |
| `POST /api/v1/decisions/{id}/go` | `{"words"}` (when relaying, the owner's go quoted); resumes an answer on hold and takes its step as things stand now. A decision that isn't on hold is `422` "That isn't on hold." |
| `POST /api/v1/decisions/{id}/answer` | `{"option"}` (a label, any case) or `{"text"}`, with optional `"note"`, `"move_on"` and, when relaying, `"words"`. `move_on` is `true` to take the answer's step now (a question moves its backlog tickets to Todo; an Approve of a plan, merge or release releases its step) or `false` to hold it for `go`; absent, an answer that has a step holds, so nothing moves on by accident. Where the answer has no step, `move_on` absent answers plainly and `false` is `422` "Only an answer that moves something on can be held." On an approval, `text` that reads Approve is `422` "Choose Approve."; only the Approve option approves. Answers an open question or approval; on a ruling it overrules the answer, which the decision's history keeps. An answered question or approval, or a withdrawn decision, is `422` |
| `POST /api/v1/decisions/{id}/withdraw` | Nothing; withdraws an open question or approval. Only who asked, or the owner |
| `GET /api/v1/wait` | Waits, holding the request for up to `timeout=S` seconds (1 to 50, default 50), until every condition given holds: `decision=ID` (repeatable, up to 20) is no longer open (answered, held or not, or withdrawn), `ready=TICKET` is ready as `/ready` reads it, and with `for_me=1` a decision you asked was answered, withdrawn or resumed after event `since=SEQ` (default: now). At least one is needed, else `422`; an unknown decision or ticket is `404`. Answers `200` with `{"done", "seq", "decisions", "tickets", "changed", "note"}`: `decisions` the named ones, `tickets` the ready one with `ready` and its `readiness`, `changed` the decisions `for_me` found, and `seq` the newest event the answer was checked against, to pass as `since` next time. A named decision withdrawn ends the wait at once. At the timeout, or when the server stops, `done` is `false` and `note` says to wait again. While it waits, the request's [session](#agent-sessions) shows `waiting` `decision`, with `waiting_on` the decisions named. The wait that ends it (done, or a named decision withdrawn) clears that again; one that times out or ends with the server keeps it for the next request, so a wait that repeats doesn't flicker, and it clears with the session's next hook or its lapse if none comes |

A decision has `id`, `project`, `tickets`, `kind`, `subject` (approvals), `question`, `options`, `recommended` (an option's label, empty for none), `recommendation`, `why`, `run`, `head`, `tag`, `runs`, `state`, `asked_by` and `asked_at`, `held` (true while an answer waits for `go`), `step` (with the workflow on: `applies` when answering can move on or hold, and `label` for where moving on goes), and once answered `answer`, `note`, `answered_by` and `answered_at`. `answered` is `direct` or `relayed` when the owner answered, with `relayed_by` (the agent) and `words` (the owner's, quoted) for a relayed one; a ruling an agent made has none until the owner overrules it. An approval's `approves` names its approving option. An approval of a plan answered `Approve` records, for each ticket, an entry in `approvals`: `ticket`, `requirement_hash` (a SHA-256 of the ticket's title and description as approved), `plan_revision` (the ticket's own plan's revision, or `0` when it has none: a sub-ticket then relies on its epic's own approval) and `at`; the approval also pins each repo file the ticket references, at main's commit (see [Readiness](/help/agent-workflow#readiness)). Any other answer records none. A plan approval also has `asked`, what an `Approve` covers, as asked: for each ticket its `ticket`, `plan_revision`, `parent` (its epic's key, left out for none) and `children` (its sub-tickets, each `key` and `title`). If any of that changes before the answer, `Approve` is `422`; ask again. An answered approval is final: to take one back, ask for a new plan approval and answer it `Request changes` (the latest answered plan approval of a ticket is the one that counts), or edit the ticket's requirement or plan, which makes the approval stale. An approval answered `Approve` with `held` true isn't a go yet: wait until `held` is false (the owner's Go) before building, merging or releasing. The events (`decision.asked`, `decision.ruled`, `decision.answered`, `decision.withdrawn`, `decision.resumed`) carry `decision_id`, `kind`, `subject`, `ticket_ids`, and the question and answer cut to 200 characters; an answer's also carry `held`, and an answer or a Go that moved tickets on to Todo carries `moved`. Only a relayed Go's `decision.resumed` carries `words`, the owner's quote cut to 200 characters; no other event carries the owner's quoted words.

## Bulk changes

`POST /api/v1/tickets/bulk` works many tickets in one request, so an agent booking a batch makes one call instead of one per action:

    {"items": [
      {"key": "VAQ-9", "claim": {"lease_minutes": 120}, "comment": "Taking this."},
      {"key": "VAQ-10", "version": 3, "update": {"priority": 2}, "move": "In review", "unclaim": true}
    ]}

- An item names a ticket by `key` and any of `project` (another project's key: the ticket moves there with its sub-tickets, as `ticket transfer` moves it, and the rest of the item names that project's statuses and milestones; the project it is already in changes nothing), `claim` and `heartbeat` (`{}`, or `{"lease_minutes"}`), `update` (the fields `PATCH` takes, without `version`), `criteria` (a list of `{"criterion", "state", "evidence", "note"}`, each as `POST /api/v1/tickets/{ticket}/criteria/{n}` takes it, `criterion` being `AC-3` or `3`), `comment` (the text), `move` (a status name; the ticket goes to the end of that column, and a move to the status it already has changes nothing, so a retried batch doesn't reorder the column) and `unclaim` (`true`).
- An item's actions run in that order: project, claim, heartbeat, update, criteria, comment, move, unclaim. The first one that fails skips the rest of that item, so a refused claim posts no comment and makes no move.
- An item's `version` is checked before any of its actions run, and again by its update, as a `PATCH` checks it. If the ticket changed since, the item is a `conflict` and nothing in it runs. A claim or a move to another project in the same item changes the version, which is allowed for: send the version you read. A result names the ticket by its key after the item, its new key when it moved.
- `heartbeat` renews your claim from now without changing the version, as its endpoint does. An `unclaim` after the same item's update or move ended your claim (a move to a done or cancelled status, a reassignment) has nothing left to do and succeeds; a claim that ended any other way (it lapsed, or was given up elsewhere) gets the normal unclaim, which refuses.
- Items stand alone and run in request order. One refused item never stops the others, and the same key may appear in more than one item.
- Each action is the same change its own endpoint makes, recorded in the ticket's history the same way.
- At most 100 items, within the 1 MiB body limit.

A call that can't run as sent is `422` and changes nothing, with `fields` naming each problem (`items`, `items[0].key` and so on): no items, more than 100, an item with no `key`, an item with nothing to do, an item with both `claim` and `heartbeat` (it can claim or renew, not both), a `version` with no `update`, a `version` inside `update` (put it on the item), a blank `move` or `project`, or a criterion with no `criterion`.

The answer is `200` with one result per item, in request order:

    {"items": [
      {"key": "VAQ-9", "ok": true, "status": "In progress", "version": 4},
      {"key": "VAQ-10", "ok": false, "status": "Todo", "version": 5,
       "error": {"code": "conflict", "message": "VAQ-10 changed since you read it."},
       "skipped": ["move", "unclaim"]}
    ]}

`status` and `version` are the ticket as the item left it. `error` has the same `code`, `message` and `fields` as a refusal from the item's own endpoint, and `skipped` lists the actions that didn't run. If the request ends before every item has run (the client went away, or the server is stopping), an item whose actions all ran is `ok` and carries the ticket's `status` and `version`, even when the request ends right after it. Only the item the request was cut off in, and each item after it, have the code `cancelled`, with the actions that didn't run in `skipped`; the actions before those ran.

## Errors

Every refusal has the same shape:

    {"error": {"code": "invalid", "message": "Enter a title.", "fields": {"title": "Enter a title."}}}

| Status | Code | Meaning |
|---|---|---|
| — (in a bulk result only) | `cancelled` | The request ended before that item finished |
| 400 | `bad_request` | The body isn't one JSON object of known fields |
| 401 | `unauthorized` | No valid token |
| 403 | `forbidden` | Only the owner may do this (an export, a snapshot) |
| 404 | `not_found` | No such project, ticket, comment, link or token, or no such endpoint |
| 405 | `method_not_allowed` | The endpoint exists but not for that method (say, `DELETE` on a ticket) |
| 408 | `timeout` | An upload's file didn't arrive within 5 minutes; try again on a faster connection |
| 409 | `conflict` | The ticket changed since the `version` you sent (an edit, or a tag change in project settings), or its plan or a project's brief since the `revision` you sent; `current` holds the ticket, the plan or the brief as it is now |
| 413 | `too_large` | The body is over 1 MiB, or an uploaded file is over 10 MB |
| 422 | `invalid` | The change was refused; `message` says why and `fields` names the fields. Deleting an attachment you didn't upload (and aren't the owner) is a 422 with `fields.attachment`, not a 403 |
| 503 | `busy` | The server is already reading as many repositories as it will at once (4, the ticket commits route); try again after `Retry-After`, 2 seconds |
| 500 | `server_error` | Something broke on the server; its log has the details |
| 500 | `missing_file` | An export found an attachment whose file is missing from storage; `message` names it and its ticket |
| 500 | `damaged_file` | An export found an attachment whose file in storage isn't the size its record says; `message` names it and its ticket |
| 422 | `no_session` | A call for the request's own session (`/sessions/current/touch`) came from outside a session |
| 422 | `export_too_large` | An export's `export.json` would be larger than 256 MB, more than `vaquero import` reads; nothing is sent |
| 507 | `low_space` | A snapshot was refused for want of free disk space; nothing was saved |

On a `409`, read `current`, decide, and send again with its `version`. See [Editing and conflicts](/help/editing-and-conflicts).
