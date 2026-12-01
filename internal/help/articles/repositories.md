---
title: Repositories
section: using
summary: Point a project at a git repository: its path, main branch, remote and how often to fetch.
order: 8
---
A project can name the git repository its work lives in. Vaquero reads it to show files and history next to tickets, and never changes it.

## Settings

Open the project's settings and choose Repository (`/p/{key}/settings/repository`). It has four fields:

- Repository path: an absolute path to the repository's work tree. Vaquero saves the work tree's root, even when you name a folder inside it.
- Main branch: the branch Vaquero treats as the truth, `main` unless you change it. The repository must have it.
- Remote: one of the repository's remotes. Leave it on the default to use `origin` when the repository has it. Its URL is shown, without any user name or password.
- Fetch every N minutes: how often to fetch the remote, from 5 to 1440; 0 means never.

From the command line, `vaquero project edit KEY --repo PATH --main-branch NAME --remote NAME --fetch-minutes N` sets the same things. The [API](/help/api) takes `repo_path`, `main_branch`, `remote` and `fetch_minutes` on `PATCH /api/v1/projects/{key}`, and a project's answer has a `repo` object once a path is set.

Only the owner changes the path, main branch and remote, because the project's readiness will depend on them. An agent can change how often the repository is fetched.

## References

A ticket can point at the documents that govern it: a requirement, a design, a plan, a spec or something else. A reference is either a path in the project's repository, such as `docs/design.md`, or an http or https URL. A path needs the project's repository to be set first, and it doesn't have to exist on main yet, so you can reference a file you are about to write. Adding a reference never runs git.

Each reference has a kind and, if you like, a label (shown instead of the target, up to 120 characters) and an anchor, a heading in the target such as `acceptance-criteria` (lower-case letters, digits and hyphens), which only changes where the link lands. A ticket can reference a target once for each anchor.

The ticket page lists them under References: a repo path opens the file view, a URL opens in a new tab, and Remove asks before it deletes. References move with a ticket to another project; a repo path is then read against the new project's repository.

On the ticket's page, the References tab's Add reference opens a form: the kind, the target, an anchor and a label. Until the project's repository is set, only URLs are taken, and a refused field says why under its box with what you typed kept. Remove asks first.

From the command line, `vaquero ref new TICKET KIND TARGET --anchor A --label L` and `vaquero ref delete TICKET ID`; `vaquero ticket show` lists a ticket's references with their ids. Agents use the `create_reference` and `delete_reference` [tools](/help/mcp). The [API](/help/api) has `POST /api/v1/tickets/{ticket}/refs` and `DELETE /api/v1/tickets/{ticket}/refs/{id}`, and a ticket's answer has `references`.

## Reading files and commits

A repo path reference opens the file view, `/p/{key}/files/{path}`: the file as it is on the main branch, or at a branch, tag or commit hash with `?at=`. A Markdown file (`.md`, `.markdown`) is rendered the same safe way as a ticket's description; anything else is shown as plain text. Read at a revision, a Markdown file's links to other files in the repository keep that revision, so following them stays at the same point in history. Files over 512 KiB, and files that aren't text, aren't shown. Opened from a reference on a ticket whose plan is approved, the view says whether the file changed on main since the approval pinned it, with Show changes to see how, or was renamed or removed (see [Readiness](/help/agent-workflow#readiness)). On a Markdown file at main that tickets in the project reference, a Tickets panel below the document lists them: those that reference the whole file, then each heading in order with the tickets that reference it ("No ticket" when none), each with its status and acceptance criteria count, and last "Headings not in this file" for tickets whose anchor matches no heading. It isn't shown at a revision. A path or revision that could make git do something other than read (`..`, a leading `-`, `HEAD@{1}` and the like) is refused before git runs.

The project's Docs page, `/p/{key}/docs` (Docs in the sidebar and the top bar, or `g d`), lists the Markdown files on the main branch, `.md` and `.markdown` in any case, by folder with the top level first, each opening the file view. Below them, Referenced by tickets lists each repo path the project's tickets reference, with those tickets. It lists at most 2000 files, and says "Showing the first 2000." when there are more (a very large repository can stop it sooner). Without a repository it says "Set this project's repository in settings to see its documents.", and with no Markdown file, "No Markdown files on main." It reads git when you open it and never changes anything.

A ticket's page lists its commits under Commits: the commits on the main branch whose message names the ticket in parentheses, `(VAQ-12)` but not `(VAQ-123)`, newest first, at most 50, with the lines they added and removed, the files they touched, and the first release tag that contains them. A ticket moved from another project keeps the commits made under its old key. The list is read after the page loads, so a slow repository never holds the page up.

The same reads fill the [lifecycle strip](/help/projects-and-tickets#the-ticket-page) under the ticket's field bar. Its Merged cell is "main ✓" whenever a commit mentions the ticket, since the commits are read from main, then whether the newest of them is on the remote's main branch as of the last fetch: "main ✓ · origin ✓" or "main ✓ · origin not yet". Until Vaquero has fetched the remote, the remote part reads "unknown until fetched"; a repository with no remote reads just "main ✓". The check is `git merge-base --is-ancestor` against `refs/remotes/{remote}/{main}`, a read like the rest.

From the command line, `vaquero file KEY PATH --at REV` prints a file and `vaquero commits TICKET` lists the commits. Agents read files with the `read_file` [tool](/help/mcp). The [API](/help/api) has `GET /api/v1/projects/{key}/files/{path}`, `GET /api/v1/tickets/{ticket}/commits` and `GET /api/v1/projects/{key}/repo/status`, which compares the main branch and the local branches with the remote's as of the last fetch, without contacting it.

## Commits, branches and releases

Three more views read the repository, each only from a local clone and never fetching.

- `/p/{key}/commits/{hash}` shows one commit: its subject (ticket keys in it link), author, date in UTC, lines added and removed, and each file it touched. A file that is still there at that commit opens the file view at it; a deleted file is plain text. It says whether the commit is on the main branch and which release first holds it. An abbreviated hash (7 to 40 hex digits) goes to the full one.
- `/p/{key}/branches/{name}` shows a local branch: the newest 200 commits it has that the main branch hasn't, "Merged into main." once it is merged, and "Run NAME →" when a [run](/help/agent-workflow) uses it. Opening the main branch itself lists nothing.
- `/p/{key}/releases/{tag}` shows a local tag with the commits since the tag before it in version order (newest 200), or "The first release." when there is none before it.

They are linked from a ticket's lifecycle strip (Merged opens the newest commit, Released the release), from each row of its Commits section, which also lists the ticket's branches (named after its key, or its unmerged run's), and from a run's branch name. A name the repository doesn't have is a page that says so; a hash or name git could misread is refused before git runs.

A ticket page's text names these too. After the page loads, the page asks `/p/{key}/git-links` once for every path, commit, branch and tag it names, and links the ones the repository has, so a name git doesn't know stays plain text. The answer is never kept by the browser, and the page itself runs no git. The server reads at most four repositories' worth of links and commits at once, across every open tab; when it is busy the page keeps the names as plain text, and the Commits section says to reload, and each asks again at the next load (the server answers `503` with `Retry-After: 2`).

## Fetching

Fetching is off by default (fetch every 0 minutes) and is the only thing in Vaquero that contacts a remote. Everything else reads the repository as it is on disk, so the status and the readiness checks are as fresh as the last fetch.

Set Fetch every N minutes (5 to 1440) and the server fetches the project's remote whenever its last fetch is that old, one repository at a time; projects that share a repository share one fetch. Fetch now on the settings page, `vaquero fetch KEY` and `POST /api/v1/projects/{key}/repo/fetch` fetch at once, whatever the interval, and anyone may use them. A fetch updates only Vaquero's view of the remote (its branches under `refs/remotes/` and its tags under `refs/vaquero/remote-tags/`): never your branches, your tags or your work tree, and it writes no event. It uses your own git credential helpers, never prompts and gives up after 60 seconds, so a remote that wants a password fails instead of waiting.

When a fetch fails, the settings page shows when and why (git's first line, such as "Could not resolve host"), and the API's `last_fetch_error` has it, until a fetch succeeds or the server restarts. Reading files, commits and the status keeps working.

## When git is missing

Without git installed, the section says "Git isn't installed, so repository features are off." and its fields are disabled, and the file view and a ticket's Commits say "Git isn't installed." Vaquero needs git 2.31 or later; with an older git they say "Git 2.31 or later is needed." instead, and "Couldn't read git's version." when git doesn't say which it is. Nothing else in Vaquero depends on git.

A partial clone (one cloned with `--filter`, which leaves some file contents on the remote) needs git 2.44 or later: Vaquero never downloads a missing file to read it, and only from 2.44 can git be told not to. With an older git the repository is refused with "Partial clones need git 2.44 or later." In a partial clone a file whose contents aren't on disk can't be shown, and a readiness check that needs one says "Can't check its files: the repository can't be read." until a fetch or checkout brings it.

## What stays local

Vaquero runs git only to read. The one exception is [fetching](#fetching), which is off by default and is the only thing that contacts a remote.
