---
title: The command line
section: command-line
summary: Every vaquero command, its exit codes, servers, and how scripts and agents should use it.
order: 1
---
The `vaquero` program is also the command line. Most commands talk to a Vaquero server over [the API](/help/api); `serve`, `version`, `docs`, `workflow` and the few marked below don't. With the built-in `local` server they talk to the server on this machine, and start it in the background if it isn't running, saying once on standard error where it is (`Vaquero is running at http://127.0.0.1:7878.`).

## Commands

Every command that talks to a server takes `--server NAME`, `--agent NAME` and `--json`. On this machine, `--agent` (or `VAQUERO_AGENT`) makes the command act as that agent instead of you; the agent is created the first time its name is used. Flags may come before or after the other arguments. `-` as a comment's text (or `--body -`, `--description -`) reads standard input.

| Command | What it does |
|---|---|
| `vaquero serve` | Run the server in the foreground |
| `vaquero version` | Print the version |
| `vaquero stop` | Stop the server running in the background on this machine |
| `vaquero password` | Set the owner's password, the one hosted mode signs in with. It asks twice, "New password" and "Again", with nothing shown as you type; when standard input isn't a terminal, one line of it is the password, with its line ending dropped and nothing else trimmed. At least 12 characters. It never starts a server: with none running it sets the password in this machine's database, otherwise it asks the running server with the local token. Setting it signs every other browser out. It uses this machine's server even after `vaquero server use`, unless `--server` is given; it refuses a running server older than this vaquero and says what to do; and it waits while a restore or import runs. Only you, on this machine, set it; a saved remote server and an agent are refused |
| `vaquero backup list` | The database snapshots in the data directory, newest first; needs no server |
| `vaquero backup restore NAME` | Put a snapshot in place of the database, saving the current one as a snapshot first; stop the server first. See [Your data and backups](/help/data-and-backups#restoring-a-snapshot) |
| `vaquero backup compact` | Shrink the database to what it holds (deleted attachments leave space behind), saving it as a snapshot first; all or nothing; stop the server first. See [Your data and backups](/help/data-and-backups#compacting-the-database) |
| `vaquero export FILE\|-` | Write all your data to a `.tar.gz`, or with `-` to standard output; the owner only. See [Your data and backups](/help/data-and-backups#exporting-everything) |
| `vaquero import FILE` | Restore an export into an empty instance, all or nothing; stop the server first. See [Your data and backups](/help/data-and-backups#importing-an-export) |
| `vaquero import linear FILE.csv [--project KEY]` | Make tickets from Linear's issue export, keeping team keys and issue numbers, into a new or empty project. See [Importing from Linear](/help/data-and-backups#importing-from-linear) |
| `vaquero logs [-n 100] [-f] [--path]` | The last lines of the server's log (100 unless `-n`); `-f` keeps printing new lines, across the log's move to `.1` at 10 MB, until Ctrl-C; `--path` prints only where the log is. Reads `vaquero.log` in the data directory, or the service's log under `brew services`; needs no server. See [Installing and upgrading](/help/installing-and-upgrading#the-servers-log) |
| `vaquero open [KEY\|TICKET]` | Open the web pages in your browser: the projects page, a project's Focus page (`vaquero open VAQ`) or a ticket's page (`vaquero open VAQ-12`); starts the server like any command; prints the address when no browser can be opened. With `--server NAME` it opens that server's address |
| `vaquero docs [TOPIC]` | List these help articles, or print one as markdown; needs no server |
| `vaquero me [--name NAME] [--avatar FILE \| --remove-avatar]` | Show your [profile](/help/your-profile), or change it: `--name` sets the display name (empty shows Owner again), `--avatar` uploads a PNG, JPEG or WebP image of up to 256 KB, `--remove-avatar` goes back to your initials. Only you, not an agent, change it |
| `vaquero projects` | List projects with their open ticket counts |
| `vaquero project new KEY NAME [--description TEXT]` | Create a project |
| `vaquero project show KEY` | Show a project |
| `vaquero project edit KEY [--name NAME] [--description TEXT] [--workflow on\|off] [--repo PATH] [--main-branch NAME] [--remote NAME] [--fetch-minutes N]` | Change its name or description, turn the [agent workflow](/help/agent-workflow) on or off, or set its [repository](/help/repositories): `--repo` is an absolute path (empty clears it), `--remote` empty means origin, `--fetch-minutes` is 0 or 5 to 1440. Only the owner, not an agent, changes `--repo`, `--main-branch` and `--remote` |
| `vaquero project key KEY NEWKEY` | Change its key (links that use the old key stop working) |
| `vaquero project icon KEY --monogram\|--glyph NAME\|--image FILE\|--remove-image` | Set its [icon](/help/projects-and-tickets#project-icons): its monogram, a glyph from the list, or a PNG, JPEG or WebP image of up to 256 KB. `--remove-image` deletes the uploaded image; if the project was showing it, it shows its monogram instead |
| `vaquero project link KEY depends-on\|relates OTHER` | Say the project depends on or relates to another; see [Project links](/help/projects-and-tickets#project-links). `vaquero project show` lists its links with their ids |
| `vaquero project unlink KEY ID\|OTHER` | Remove one of its links by id, or every link between it and another project |
| `vaquero brief show KEY [--revision N]` | A project's [brief](/help/briefs): its revision, who wrote it and when, then its text; `--revision` shows an earlier one |
| `vaquero brief save KEY FILE\|- [--revision N]` | Write the brief from a file, or `-` for standard input. A project's first brief needs no `--revision`; after that, pass the revision you read. If someone saved since, nothing is written, the brief as it is now is printed and the exit code is 3 |
| `vaquero statuses KEY` | A project's statuses in board order, with each one's category and ticket count |
| `vaquero status new KEY NAME --category C [--before S \| --after S]` | Create a status; without `--before` or `--after` it goes after the last status of its category. Categories are `backlog`, `todo`, `in progress`, `in review`, `done` and `cancelled` |
| `vaquero status edit KEY NAME --name NEW` | Rename a status |
| `vaquero status move KEY NAME --before S \| --after S` | Move a status next to another, in one step |
| `vaquero status delete KEY NAME` | Delete a status no ticket uses; each category keeps at least one |
| `vaquero tags KEY` | The tags a project's tickets carry, with how many of its tickets carry each |
| `vaquero tag edit KEY NAME --name NEW [--merge]` | Rename a tag on the project's tickets; a name another of its tags has is refused (exit 3) unless `--merge`, which merges the two |
| `vaquero tag delete KEY NAME` | Take a tag off every ticket in the project |
| `vaquero milestones KEY` | A project's milestones with their due dates, done and total tickets, and whether each is open |
| `vaquero milestone new KEY NAME [--description TEXT] [--due DATE]` | Create a milestone; dates look like 2026-12-31, and `-` as the description reads it from standard input |
| `vaquero milestone edit KEY NAME [--name NEW] [--description TEXT] [--due DATE]` | Change only what is given; `--due ""` clears the date, and `-` as the description reads it from standard input |
| `vaquero milestone close KEY NAME` / `reopen KEY NAME` | Close a milestone when it ships, or open it again |
| `vaquero tickets KEY [--status S] [--tag T] [--priority P] [--milestone NAME] [--mine] [--agents] [--all] [--limit N]` | List tickets; done and cancelled are left out unless `--status` or `--all` |
| `vaquero ticket show TICKET` | A ticket with its sub-tickets, links, references and comments; with the agent workflow on, its readiness, and when it needs a plan approval asked, the `vaquero open` command for the page that asks |
| `vaquero ticket new KEY TITLE [--body TEXT] [--status S] [--priority P] [--tag T]... [--parent TICKET] [--milestone NAME] [--assignee NAME] [--tier T] [--model M]` | Create a ticket; prints its key. `--tier` is `design`, `light`, `standard` or `heavy` (see [tiers](/help/agent-workflow#execution-tiers)), and `--model` an exact model for it |
| `vaquero ticket edit TICKET [--title TEXT] [same flags] [--add-tag T]... [--remove-tag T]... [--version N]` | Change only the fields given; `--tier ""` and `--model ""` clear them |
| `vaquero ticket move TICKET STATUS` | Move a ticket to a status |
| `vaquero ticket transfer TICKET KEY [--version N]` | Move a ticket, with its sub-tickets, to the project KEY; prints its new key. Its old key keeps working. See [Moving a ticket to another project](/help/projects-and-tickets#moving-a-ticket-to-another-project) |
| `vaquero comment new TICKET TEXT` | Add a comment |
| `vaquero plan show TICKET [--revision N]` | A ticket's [plan](/help/agent-workflow#plans): its revision, who wrote it and when, then its text; `--revision` shows an earlier one |
| `vaquero plan save TICKET FILE\|- [--revision N]` | Write the plan from a file, or `-` for standard input. A ticket's first plan needs no `--revision`; after that, pass the revision you read. If someone saved since, nothing is written, the plan as it is now is printed and the exit code is 3 |
| `vaquero ticket link TICKET blocks\|relates\|duplicates OTHER` | Link two tickets |
| `vaquero ref new TICKET KIND TARGET [--anchor A] [--label L]` | Add a [reference](/help/repositories#references): `KIND` is `requirement`, `design`, `plan`, `spec` or `other`, `TARGET` a repo path or an http or https URL |
| `vaquero criteria TICKET` | A ticket's [acceptance criteria](/help/criteria): each one's number, state and first line, with its evidence underneath; evidence not yet checked says why, such as "Not on main yet." |
| `vaquero criterion met TICKET AC-N [--test PATH:NAME]... [--commit SHA]... [--review DECISION]... [--note TEXT]...` | Mark a criterion met with at least one piece of evidence: a test as `path:Name`, a commit, a decision's id or a note |
| `vaquero criterion reopen TICKET AC-N [--note TEXT]` | Reopen a criterion: you, or the agent that marked it |
| `vaquero criterion waive TICKET AC-N --note TEXT` | Waive a criterion, saying why: the owner only, acting directly |
| `vaquero ref delete TICKET ID` | Remove one of a ticket's references; `ticket show` lists them with their ids |
| `vaquero file KEY PATH [--at REV]` | Print a file from the project's [repository](/help/repositories#reading-files-and-commits) as it is on the main branch, or at a branch, tag or commit hash; a file too large to show (over 512 KiB) or not text is an error; on a terminal control characters are left out, piped or redirected the file is exact |
| `vaquero commits TICKET` | The commits on the main branch whose message names the ticket, as `(VAQ-12)`, newest first (at most 50), with the lines added and removed and the first release tag that contains them |
| `vaquero fetch KEY` | Fetch the project's [repository](/help/repositories#fetching) remote now. Prints "Fetched KEY."; a failed fetch exits 1 with git's first line. |
| `vaquero ticket unlink TICKET OTHER` | Remove the links between two tickets |
| `vaquero attachment new TICKET FILE... [--name NAME]` | Attach files (up to 10 MB each) and print a Markdown reference for each, to paste into a description or comment; `-` reads standard input and needs `--name`. See [Attachments](/help/attachments) |
| `vaquero attachment list TICKET` | A ticket's files: id, name, size, who attached it and when |
| `vaquero attachment move --to sqlite\|dir\|s3 [--delete-old]` | Move every attachment's file to other storage, checking each copy, then switch to it; `--delete-old` deletes the old copies once the switch is made; resumes if interrupted; stop the server first. See [Your data and backups](/help/data-and-backups#moving-attachments-to-other-storage) |
| `vaquero attachment delete ID` | Remove an attachment; only the person who attached it, or the owner, can |
| `vaquero runs KEY` | A project's [runs](/help/runs), unmerged first: name, state, number of tickets and branch. "No runs yet." when there are none |
| `vaquero run new KEY NAME [--branch B] [TICKET...]` | Make a run of the tickets named, on a branch (the name by default). Prints "Made run-w." The name is lower-case letters, digits and hyphens, at most 40, in any case |
| `vaquero run show KEY NAME` | A run's state, branch, tickets (with the models that worked them), the commit a merge approval pinned and its decisions' ids. The state is read from git, and the line "Can't check the branch: why." appears when it can't be |
| `vaquero run edit KEY NAME [--add TICKET]... [--remove TICKET]... [--branch B]` | Add tickets, remove them, or change the branch. Prints "Changed run-w." A run that is merged, or has an open merge approval, can't be changed |
| `vaquero run delete KEY NAME` | Remove an unmerged run; its tickets stay where they are. Prints "Removed run-w." |
| `vaquero audits KEY [--kind KIND] [--limit N]` | A project's [audits](/help/agent-workflow#audits): one row per kind (QA, Hygiene, Continuity, Docs) with `AUDIT`, `LAST RUN`, `BY`, `COMMIT`, `TICKETS` (how many it filed), `DAYS` (whole UTC days since) and `RUNS SINCE` (runs merged since); a kind that never ran says "never". `--kind` adds that kind's records, newest first (`AT`, `BY`, `COMMIT`, `TICKETS`); `--limit` (1 to 100, default 20) bounds them |
| `vaquero audit record KEY KIND [--commit SHA] [--note TEXT\|-] [--ticket TICKET]...` | Record that an audit of KIND (`qa`, `hygiene`, `continuity` or `docs`, in any case) ran on a project. `--commit` is 7 to 64 hexadecimal characters, `--note` at most 500 characters (`-` reads standard input), and each `--ticket` is one the audit filed. Any actor may record, with the workflow on or off. Prints "Recorded the hygiene audit of VAQ." |
| `vaquero worklog new TICKET TEXT` | Log what was done on a ticket, apart from its comments; `-` reads standard input. Prints "Logged on VAQ-1." |
| `vaquero worklog next TICKET TEXT` | Set a ticket's [next line](/help/briefs#the-next-line): what comes next, kept current while you work; `-` reads standard input. Prints "Next line set on VAQ-1." |
| `vaquero worklog list TICKET` | A ticket's work log, newest first: when, who, and the first line of each entry cut to 80 characters, a next line's starting "Next:" |
| `vaquero search WORDS...` | Search titles, descriptions and comments |
| `vaquero activity [--after SEQ \| --before SEQ] [--limit N] [--project KEY] [--who owner\|agents\|agent:NAME] [--kind GROUP]... [--ticket KEY] [--from DAY] [--to DAY]` | The newest changes (oldest of them first), or those after or before SEQ; reorders within a column are left out unless `--kind reorders`. `--kind` repeats and takes the groups listed under [the Activity page](/help/the-board#the-activity-page); `--ticket` gives a ticket's whole history, old keys included; `--from` and `--to` are UTC days, inclusive. When more match than were shown, stderr says "More: run with --before SEQ" (so `--json` and pipes stay clean) |
| `vaquero ready [KEY] [--limit N] [--plan]` | Tickets ready to be worked on, most urgent first; every project unless KEY. `--plan` lists the tickets that need a plan instead, oldest change first |
| `vaquero claim TICKET [--lease 30m]` | Claim a ticket for 1 minute to 2 hours (default 15 minutes); see [Agents and claims](/help/agents-and-claims) |
| `vaquero heartbeat TICKET [--lease 30m]` | Extend your claim from now |
| `vaquero unclaim TICKET` | Give up your claim; the status and assignee stay |
| `vaquero decisions [KEY] [--state open\|answered\|withdrawn] [--kind question\|ruling\|approval] [--ticket T] [--run NAME] [--limit N]` | [Decisions](/help/agent-workflow#decisions), newest first; every project unless KEY. `--run` (with KEY) lists only the decisions naming that run |
| `vaquero decision show ID` | A decision: the question, its options, and the answer with who gave it, directly or relayed; for a plan approval, what approving covers (each ticket's plan revision, epic and sub-tickets); while it waits, the link that opens it in the inbox |
| `vaquero decision ask KEY QUESTION [--ticket T]... [--option "LABEL: TRADE-OFF"]... [--approval plan\|merge\|release] [--recommend LABEL] [--recommend-why TEXT] [--why TEXT] [--run R]... [--tag VERSION] [--assumed [--source WHERE]]` | Ask a question, or with `--approval` ask for an approval; prints its id. `--assumed` records an assumption for the owner to confirm or change, without options, and `--source` says where it was written. A merge approval takes one `--run`, the run to merge, covers all of the run's open tickets (leave `--ticket` out) and pins its branch head; a release approval takes `--tag` (its version, such as v0.1.11) and one or more `--run`, the merged runs it covers. Each `--option` is a label, then optionally a colon and its trade-off; an approval's options must include `Approve`. `--recommend` names the option you recommend (one of the options, in any case) and `--recommend-why` says why |
| `vaquero decision rule KEY QUESTION ANSWER [same flags] [--note TEXT] [--found SOURCE]` | Record a ruling you made, answered with ANSWER (an option's label, or words). `--found` records a decision made earlier, found in SOURCE (a document, a ticket or a commit) |
| `vaquero stopped KEY` | [Where the project stopped](/help/briefs#where-it-stopped): what was in progress with its last entry and next line, the next ready tickets, the open questions and assumptions, and the unmerged branches |
| `vaquero trail KEY [--kind decided\|called\|assumed] [--limit N]` | A project's [trail](/help/briefs#the-trail), oldest first: when, the kind (`decided`, `found`, `called`, `assumed` or `brief`), the decision's id, the question, the answer and who |
| `vaquero decision answer ID [OPTION] [--text TEXT] [--note TEXT] [--words TEXT] [--move-on \| --hold]` | Answer as the owner: an option by label, or `--text`. On an approval, `--text` that reads Approve is refused ("Choose Approve."); only the Approve option approves. With `--agent`, the answer is relayed by that agent and needs `--words`, the owner's answer quoted. On a ruling, it overrules. Where the answer has a step (a question that moves its backlog tickets to Todo, or an Approve of a plan, merge or release, with the workflow on), say `--move-on` to take it now or `--hold` to record the answer and wait for `go`; without either, exit 2 "Say --move-on or --hold."; where nothing moves on, either flag is a usage error |
| `vaquero decision go ID [--words TEXT]` | Resume an answer that is on hold: its step is taken as things stand now. Owner, or with `--agent` relayed with `--words`, the owner's go quoted. `decision show` prints "On hold: Go with vaquero decision go ID"; `ticket show` prints "Go with: vaquero decision go ID" under Readiness |
| `vaquero decision withdraw ID` | Withdraw an open question or approval |
| `vaquero wait [DECISION...] [--ready TICKET] [--for-me] [--timeout D]` | Wait until every named decision is answered (an answer on hold counts, marked held) or withdrawn, the `--ready` ticket is ready, and with `--for-me` a decision you asked is answered, withdrawn or resumed; then print each answer: the option, held, who answered and, when relayed, by whom with the owner's words. `--timeout` (such as `30m`) gives up after that long; there is none by default. While it waits, its [agent session](/help/agents-and-claims#agent-sessions) shows it waiting on the decisions. Run it in the background from an agent: it ends, waking the agent, when the owner answers. When the server can't be reached, it starts the local one again and retries, waiting 1, 2, 4, then 5 seconds between tries, for up to a minute (or until `--timeout`). Exits 0 when done, 4 when `--timeout` passed, 5 when a named decision was withdrawn, and 1 when the server can't be reached or refused (a decision deleted with its project, say), printing its message: report the message and stop |
| `vaquero mcp [--agent NAME] [--model ID]` | An MCP server on standard input and output, for agent clients that launch one; `--model` (or `VAQUERO_MODEL`) names the model the session runs, recorded with each change. It registers an [agent session](/help/agents-and-claims#agent-sessions) while it runs; see [MCP](/help/mcp) |
| `vaquero connect [KEY] [--agent NAME] [--yes] [--dry-run]` | Run in a repository: connects its coding agent sessions to Vaquero by writing two files into the main checkout, from a linked worktree too, and proposing a third when it is missing. A linked worktree reads its own copies, so it is connected once its branch has the committed files. `.mcp.json` gets the `vaquero` server, `vaquero mcp --agent NAME` (`--agent`, else `VAQUERO_AGENT`, else `claude`); `.claude/settings.json` gets the [session hooks](/help/agents-and-claims#session-hooks), each running `vaquero session hook 2>/dev/null || true` so a clone without Vaquero shows no hook error. When `.vaquero/workflow.md` is missing it proposes [workflow settings](/help/agent-workflow#workflow-settings) read from the repository, never running anything: the gate from the Makefile's `vet`, `lint`, `test` and `check` targets, else `package.json`'s `lint`, `check` and `test` scripts, else `go test ./...` for a `go.mod`, else a gate that fails until you replace it; the branch patterns from a prefix (such as `feature/` or `run-`) most of the last 50 branches share; the commit subject with `{Area}: ` when most of main's last 50 subjects start with an area and a colon; the rest from the template. It prints the proposal, where each part came from, and asks "Write it? [y/N]" on a terminal; `--yes` writes it without asking. Without a terminal, or with `--json`, and without `--yes`, it writes the other files, not the proposal, says so, and exits 0 (`--json` gives the proposal as `proposal`). What it writes passes `vaquero workflow settings --check`; check it and commit it. A file already there is never touched, whatever it holds. Everything else in both JSON files is kept; a file that isn't valid JSON is refused, exit 1, and nothing is written. It prints what changed in each file, or "Already connected." and writes nothing; `--dry-run` prints what it would change, the proposal too, never asks or writes, and starts no server (with none running it says it didn't check the project). A `vaquero` entry that differs is replaced whole. It then says which project uses the repository; when none does, or not KEY, it prints the `vaquero project edit KEY --repo PATH` line to set it, and the files are written anyway. An unknown KEY exits 1 with nothing written; outside a git repository it exits 1. Commit the files so every clone is connected |
| `vaquero sessions [--all]` | The live agent sessions: name (SHARED when another live session works in the same worktree, or on the same branch of the same repository, and `*` on the session the command runs in), agent, branch, worktree, project, what it waits on, what it is doing and when it was last seen. `--all` adds the sessions that ended in the last day |
| `vaquero session doing TEXT` | Say what the agent session this shell runs in is doing, at most 120 characters; empty clears it. With no live session for the shell, exit 1 "No live session found for this shell." |
| `vaquero session hook` | For a coding agent's hooks: reads the hook's input on standard input and updates the session it runs in; for `SessionStart`, prints a note when another live session shares the work. It ignores `--agent` and `VAQUERO_AGENT`: a hook acts as the token's owner, who may update any agent's session. Always exits 0 within 2 seconds and never starts a server; see [Session hooks](/help/agents-and-claims#session-hooks) |
| `vaquero workflow` | List the [workflow prompts](/help/agent-workflow#workflow-prompts) with their arguments; needs no server |
| `vaquero workflow NAME [--ticket TICKET] [--project KEY] [--kind KIND]` | Print a workflow prompt with its arguments filled in, the same text an MCP client gets: `plan --ticket TICKET`, or `audit --project KEY --kind KIND`, where KIND is `qa`, `hygiene`, `continuity` or `docs`. A missing or wrong argument exits 2 naming it: "Give --kind: qa, hygiene, continuity or docs." Needs no server |
| `vaquero workflow intake --project KEY` | Print the [intake](/help/agent-workflow#intake) prompt for a project, to hand to an agent: it reads an existing project and writes its brief, its found decisions and assumptions, and one "Where next?" question, changing nothing else, or drafts an empty project's brief from your first sentence of direction; needs no server |
| `vaquero workflow pack KIND` | Print an audit pack template, `qa`, `hygiene`, `continuity` or `docs`, to copy into a project and fill in; needs no server |
| `vaquero workflow settings` | Print the [workflow settings](/help/agent-workflow#workflow-settings) template, the file the workflow prompts read at `.vaquero/workflow.md`, to fill in and commit; needs no server |
| `vaquero workflow settings --check [FILE]` | Read a settings file (default `.vaquero/workflow.md`) the way the prompts must and print each problem with its line, exit 0 when every section is readable and 1 when not (`--json` lists the problems); needs no server and no network |
| `vaquero token new NAME [--agent AGENT]` / `list` / `delete PREFIX` | API tokens; a new token is printed once. With `--agent` the token is made for that agent and acts as it (see [API tokens](/help/api-tokens#making-a-token)) |
| `vaquero server new NAME URL TOKEN` / `list` / `use NAME` / `delete NAME` | Servers to talk to; `-` as the token reads it from standard input, keeping it out of your shell history |

Priorities are `none`, `urgent`, `high`, `medium` and `low`. Statuses, assignees and milestones are given by name, in any case.

## Text that starts with a dash

Text that starts with `-`, such as a markdown list, would read as a flag. Put `--` before it: everything after `--` is taken as written.

    vaquero comment new VAQ-12 -- "- checked the logs
    - restarted the job"

## Renamed spellings

Every command now has the same verbs: `new`, `edit`, `delete`, `list` and `show`. The old spellings (`project create`, `status add`, `status rename`, `milestone add`, `tag rename`, `ref add`, `ref remove`, `token create`, `token revoke`, `attach`, `attachments`, `detach`, `comment TICKET TEXT`, `link`, `unlink`, `ticket move-to`, `release`, `profile` and `--profile`) stop with exit code 2 and name the new one, for one release. `VAQUERO_PROFILE` is still read when `VAQUERO_SERVER` isn't set. Plural commands such as `projects` and `tickets` stay as shortcuts for listing.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Done |
| 1 | Failed; the reason is on standard error |
| 2 | Used wrongly; the usage line is on standard error |
| 3 | The ticket changed since you read it (`--version` was stale), or its plan did (`plan save --revision` was stale), or a project's brief (`brief save --revision`). The ticket, plan or brief as it is now is printed; read it, then retry |
| 4 | `vaquero wait` only: `--timeout` passed before what it waits for happened |
| 5 | `vaquero wait` only: a decision it waits on was withdrawn |

## Servers

`local` is built in: the server on this machine at `VQ_ADDR` (default `127.0.0.1:7878`), with its data in `VQ_DATA_DIR`, using the token Vaquero keeps there. Commands read only `VQ_MODE`, `VQ_ADDR` and `VQ_DATA_DIR` (and `vaquero import` and `vaquero attachment move` the attachment storage settings), so a setting only the server uses, such as `VQ_LOG_LEVEL`, is checked by `vaquero serve` alone. Like the server, they read `vaquero.env` in the data directory after the environment, so a `VQ_ADDR` set there is where they look for the server, and a file other users can read stops them (see [Installing and upgrading](/help/installing-and-upgrading#settings-for-the-server)). Other servers are saved in your user config directory (`vaquero/config.json`, readable only by you) with `vaquero server new`. The server used is the `--server` flag, else `VAQUERO_SERVER`, else the one chosen with `vaquero server use`, else `local`.

## Scripts and agents

Use `--json` and check the exit code. To edit safely when someone else might change the same ticket, read it (`vaquero ticket show TICKET --json`), then edit with `--version` set to the version you read; on exit 3, read again and decide. [Editing and conflicts](/help/editing-and-conflicts) explains why.
