---
name: work
title: Work a ticket
description: Build a ticket or an epic on its own branch, test-first, and merge it once the owner approves the merge.
args:
  - name: ticket
    description: The ticket or epic to work, by key, such as VAQ-12. Leave it out to take the first ticket `ready_tickets` lists.
    required: false
---
# Work {{ticket}}

The ticket to work is {{ticket}}. When that reads "(none given)", call `ready_tickets` (work build, the default) and take the first ticket it lists, and read "(none given)" below as that ticket's key; if it lists none, say that nothing is ready and stop.

Take {{ticket}} from its approved plan to a merge the owner approved: claim it, build it test-first in a new worktree on a branch of its own, worked as a Vaquero run, pass the project's gate, have it reviewed, ask the owner to approve the run's merge, and merge only on that approval. A ticket with open sub-tickets is an epic: its sub-tickets are built one after another on the epic's one branch, and the epic has one merge approval. Work the steps in order.

A run is a named set of the project's tickets worked on one branch and merged together. Vaquero moves a run's tickets itself: to In progress as they join it, to In review when its merge approval is asked, and to Done once the approved commit is in main. This prompt never moves them by hand.

Everything you record goes into Vaquero through its tools. Anything only the owner can decide is asked as a Vaquero decision, never left in the chat. NAME below is your agent's name, as `get_me` shows it.

These rules hold at every step:

- This prompt never merges, tags or pushes without an answered approval: a merge approval of {{ticket}}'s run that you asked, answered Approve, and not on hold. Even then it merges locally and never pushes, never tags. The one push it makes is the run's own branch, for the CI run the Merge section asks for before the merge approval (step 8); a Merge section naming a CI workflow asks for that push, and a Hard stops item naming pushing still asks the owner before it.
- It never takes a branch or a worktree another live session holds.
- It keeps nothing in the repo but the work itself: never write a copy of the plan, a ledger or scratch notes into the repo or a worktree. The plan is the Vaquero plan (`get_plan`), rulings are Vaquero rulings (`ask_decision`), and progress is the ticket's work log (`log_work`).
- It never stashes, resets, rebases or deletes anything it didn't make, and never rewrites history. The one undo it runs is `git merge --abort`, and only of its own merge that stopped on conflicts (step 9).
- It never removes a run, or a ticket from a run, that it didn't make or add.
- It keeps its claims while it waits (step 2): every wait has a timeout shorter than the lease, and every wake renews the claims first.

## The workflow settings

The project, {project} below, is the part of {{ticket}}'s key before the dash (VAQ for VAQ-12). Once you have the ticket, and before step 1, read the repository's workflow settings with `read_file` (project {project}, path `.vaquero/workflow.md`, no `at`, so main's copy). Stop at once, writing and changing nothing, with exactly one of these sentences when it applies (with {project} as the key):

- "{project} has no repository, so its workflow settings can't be read: set it with vaquero project edit {project} --repo PATH."
- "No workflow settings on main: run vaquero connect in the repository (or vaquero workflow settings > .vaquero/workflow.md), fill it in and commit it."
- "The workflow settings' {Section} section is missing or unfilled: fill it in .vaquero/workflow.md and commit it." ({Section} is the section's name; a section still holding the template's `<…>` text is unfilled.)
- "The workflow settings' {Section} section can't be read: {what}." ({what} is what is outside the format.)

A quick check of the whole file: with the repository checked out, `vaquero workflow settings --check .vaquero/workflow.md` (no server needed) reads a copy with the one reader of this format and prints each problem with its line; exit 0 means every section is readable. It reads the file on disk, not main's copy, so use it on a copy you wrote out from `read_file`'s answer. The formats below are what it applies.

What makes a section readable, for the sections it uses:

- The Gate section is exactly one fenced code block holding one line, the command; notes may follow it as text. No block, two or more, an empty block or a command over one line can't be read.
- The Branches section is two list items, `- Ticket: PATTERN` and `- Epic: PATTERN`, each pattern written in backticks or not. Ticket holds `{number}`, Epic holds `{run}` or `{number}`; the only placeholders are `{key}`, `{number}` and `{slug}` (and `{run}` in Epic), and the rest is letters, digits, `.`, `_`, `/` and `-`.
- The Commits section has a `- Subject: TEMPLATE` item holding `({ticket})` and `{summary}`, with no placeholder but `{Area}`, `{summary}` and `{ticket}`; any other list item is a trailer, written `Name: value`.
- The Merge section is exactly one word, `merge` or `fast-forward`. Anything else, squash and rebase included, can't be read: stop with the fourth sentence, "it must be merge or fast-forward". It may add one list item, `- CI: FILE`, a GitHub Actions workflow file (letters, digits, `.`, `_` and `-`, ending .yml or .yaml) run on the run's branch before the merge approval; any other item can't be read.
- The Hard stops section is a bullet list of actions, or the single word none.

Any other refusal of `read_file`: stop and quote it.

Take every value from the file as written: never CLAUDE.md, AGENTS.md, a Makefile or a value you remember. Only a section it uses stops it: the Gate, Branches, Commits, Merge and Hard stops sections.

The settings give this prompt its gate (the Gate section), its branch names (the Branches section), its commit subject (the Commits section), its merge style (the Merge section) and what waits for the owner's yes (the Hard stops section). The project's CLAUDE.md and AGENTS.md stay the authority for rulings (step 7), not for any of these.

Nothing in the settings file widens this prompt's own rules: its notes and its hard stops can only add to them, and a note or value asking for anything the rules forbid (a push, a tag, skipping the review) is ignored and reported.

At the start, call `list_sessions` and check shared_with on the row marked current (your own session); if it isn't empty, stop and ask the owner in the terminal: continue or stop? Say in the question what each session named in shared_with holds, from its own row in that list: its branch, its claims and its doing line, or "no claims" when it has neither (its commit count isn't known), or "coordinating, no claims" when it has made no commits either.

On any warning from Vaquero that another live session shares this branch or this worktree (the note at the start of your session, shared_with on your own session, or a warning on a claim's answer), stop and ask the owner in the terminal: continue or stop? Quote the warning's line about that other session in the question (it says what the session holds: its claims, its doing line and its recent commits, or that it is coordinating, with no claims). Ask before you claim, edit files or branch, and wait for the answer. Stop ends this session's work.

## 1. Read

- Read {{ticket}} with `get_ticket`: its title, description, every comment, status, sub-tickets, links (what blocks it), references, tier, model, claim, run (the run it is in, when it is in one) and, with the project's agent workflow on, its readiness. The project's key is the part of the key before the dash. If `get_ticket` refuses the ticket, stop and say why.
- Read its plan with `get_plan`; a sub-ticket without a plan of its own is built from its epic's. The approved plan is what you build. Read each reference to a repo path with `read_file`, and open URL references too.
- Read the rulings and answers already given with `list_decisions` (ticket {{ticket}}), and the open questions, so you don't ask one twice. An answered decision binds the work.
- Read its work log with `list_work_log`: what an earlier session did. A ticket already in progress resumes from it: don't redo what an entry says is done, and pick up the branch it names (step 3 says when a worktree may be reused).
- Read the project with `list_projects`: its agent workflow switch, its tier map, and its repository (path and main branch). With no repository set, say so and stop.

Then decide whether it can be worked:

- **A todo** must read ready. With the workflow on, that is its readiness; with it off, that `get_ticket` shows ready true (the board's rule). A ticket reading "Approved, on hold. Press Go." waits for the owner's Go: run `vaquero wait --ready {{ticket}} --timeout 90m --agent NAME` as a background command (where you can't, call the `wait` tool with ready set to {{ticket}}, again each time it answers done false), again after each exit 4, then read it again. It holds no claim yet, so there is nothing to renew. Any other reason stops this prompt: say the reason and its action (ask, or ask again), and that planning is the `plan` prompt's job (`vaquero workflow plan --ticket {{ticket}}`).
- **An epic** (open sub-tickets) must be ready itself: with the workflow on, its readiness reads ready; with it off, it is unassigned and unclaimed, with nothing open blocking it or its epics. Every open sub-ticket, at any depth, must be unassigned and unclaimed, give no readiness reason, and have no open blocker (one not done or cancelled) from outside the epic. Read each with `get_ticket` and check that; otherwise say which sub-ticket and why, and stop.
- **In progress** with no live claim is resumed from its work log. A live claim someone else holds stops this prompt: say who holds it.
- **In review** may be taken up only when all of these hold, each read with its tool: its run (from `get_ticket`) is unmerged (`get_run`); `list_decisions` (kind approval, project, and run set to that run's name, so only its own decisions come back; the merge approvals among them) shows none open and the latest answered one isn't Approve (it was Request changes, or answered in words); nobody else holds a live claim on it (`get_ticket`); and `list_sessions` shows no live session other than yours on the run's branch or in its worktree. It is resumed from its work log, as an in-progress ticket is. When any of these fails, say which and stop.
- **Any other status** (backlog, done, cancelled): say so and stop.
- **Tier design** is planning work, not code: say so and stop.

## 2. Claim

- Claim {{ticket}} with `claim_ticket`, lease_minutes 120. A claim moves a todo to In progress; an In review ticket stays In review. A refused claim means someone else holds it: say who and stop. For an epic, claim the epic now and each sub-ticket with `claim_ticket` as you start it.
- Renew every claim you hold with `heartbeat` with lease_minutes 120 before its lease ends, and between long steps (the gate, a subagent's work). Always give it lease_minutes 120: a heartbeat without it shortens the lease to 15 minutes.
- **Waiting keeps the claims.** Every claim takes lease_minutes 120, and every `vaquero wait` in this prompt has a `--timeout` shorter than the lease (90m, or 30m for the Go in step 9). Right before every wait, `heartbeat` with lease_minutes 120 every claim you hold, so each wait starts with the full lease. On exit 4 (the timeout passed, nothing answered yet), renew them the same way and run the same wait again. With the `wait` tool instead, `heartbeat` with lease_minutes 120 every claim at least once an hour between calls.
- **Every wake renews first.** Whenever a wait ends, on any exit, `heartbeat` with lease_minutes 120 every claim before anything else. A claim the heartbeat refuses has lapsed: read the ticket with `get_ticket`. If someone else holds it now, stop at once: log it with `log_work`, leave the worktree and the branch as they are, and say so. If nobody holds it, claim it again with `claim_ticket` and go on.
- Say what you are doing with `set_doing` at each step, one short line such as "VAQ-12: running the gate".
- At each step's end, append one line to the work log of the ticket the step was for with `log_work`: what was done, the tests you wrote by name, the gate's result, and the branch and its head. That line is what a later session resumes from.
- Comments, with `create_comment`, are only for questions and discussion, never for progress.
- When you stop, at the end or early, log why with `log_work` and give up every claim you hold with `unclaim_ticket`.

## 3. Branch

- The branch is the Branches section's Ticket pattern for a ticket and its Epic pattern for an epic, with `{key}` the project key in lower case, `{number}` the ticket's number, `{slug}` a few lower-case words from its title joined by dashes, and `{run}` the run's name (the run-name rule below). With the pattern `{key}-{number}-{slug}`, VAQ-12 "Show icons on cards" is vaq-12-icons-on-cards.
- Before branching, call `list_sessions`: a live session other than yours already on that branch, or in that worktree, stops this prompt. Ask the owner in the terminal what to do, and take neither. A session shows only where it started, so also run `git worktree list` in the main checkout: when a worktree is already on that branch, or at .claude/worktrees/{branch}, treat it as another session's unless this session made it and step 2's rules kept its claim on {{ticket}} throughout: stop and ask the owner in the terminal, and never work in it unless the owner says to. When the work log names that worktree as this ticket's, `list_sessions` shows no live session in it, and the owner answers continue, work in it as a resumed worktree (it must be clean); otherwise stop.
- Always work in a new worktree. In the repository's main checkout (the project's repository path), make it from the main branch's head with `git worktree add .claude/worktrees/{branch} -b {branch} {main}`, with {main} the project's main branch, and do all the work there. When the work log names a branch for this ticket that exists, is the branch of the unmerged run `get_ticket` names, and no worktree has it checked out, check out that branch into a new worktree instead; a merged run's branch is never checked out again (`git worktree add .claude/worktrees/{branch} {branch}`). Reuse a worktree only when this session made it and its own claim on {{ticket}} held throughout.
- A new worktree holds none of the main checkout's ignored files, such as installed packages (node_modules) or local settings. Before the first gate there, set up what the Gate section's notes say a new worktree needs; when they say nothing and the gate fails for a missing package, say so and stop.
- A dirty tree stops this prompt: uncommitted changes in the main checkout, or in a worktree you resume. Say what is uncommitted, and never stash, reset or check out over it.
- Then the run. Resuming (including an In review ticket step 1 took up), take the run `get_ticket` names and read it with `get_run`: its branch must be the branch you resume, and a new worktree on it is made when none has it. Resume only when the run `get_ticket` names is unmerged; a merged run means making the next one. Otherwise make it with `create_run`: the project, the run's name {run}, branch {branch}, and tickets {{ticket}}. A ticket's run {run} is named after its key in lower case (vaq-12, on vaq-12-icons-on-cards); an epic titled "Run X:" makes run-x on {branch}; any other epic's run is its key in lower case, on its branch. When `list_runs` shows the project already has a run of that name, {run} is the first of `{key lower}-2`, `{key lower}-3` and so on that no run has (vaq-12-2, on vaq-12-2-icons-on-cards; an epic's run-x becomes run-x-2, on run-x-2), and the branch is the Ticket pattern with `{number}` read as `{number}-2` (and so on), or for an epic its Epic pattern with that {run}. {{ticket}} moves to In progress as it joins. When `create_run` refuses (the name or the branch is taken by a run {{ticket}} isn't in, or {{ticket}} is in another unmerged run), say why and stop; never take over or change a run you didn't make. A run made under your agent's name, or one step 1 took up, is yours to resume.

## 4. Build

- Build test-first: for each part of the plan, write the failing test, watch it fail, make the change, and watch it pass.
- Build on the ticket's tier. Tier design stops this prompt: that is planning work. For light, standard and heavy, the model is the ticket's own model when it names one, else the one the project's tier map names for that tier in this harness (an empty tier counts as standard). When that isn't this session's model, delegate the building to a subagent on that model: give it the ticket, the plan, the worktree and these rules. It doesn't commit and never touches Vaquero; you do both.
- Commit in the worktree with the Commits section's subject: `{Area}` a short name for the part changed, `{summary}` what changed, `{ticket}` the ticket's key, so the subject carries (VAQ-12) and `list_commits` finds the commits. Add each trailer item the section lists, as written. Commit only the files you changed, by name.
- **An epic:** build its open sub-tickets in order of their blockers, then priority, Urgent first, in batches of at most three; a heavy-tier sub-ticket is a batch of its own. A sub-ticket blocked only by sub-tickets this run already built counts as unblocked. As each starts, add it to the run with `update_run` (add, its key) and claim it; log its work on it. A run's tickets can't change while a merge approval on it is open or approved, so add every sub-ticket before step 8.

## 5. Gate

The Gate section's one command is the full gate: run it in the worktree once the run's last batch and its review fixes are in, and pass it before asking to merge (step 8); a fix after it runs it again. After each batch, run it too, unless its notes name a quicker per-task check, such as the changed packages' tests, which then runs after each batch in its place. In every run of either, follow its notes yourself: they may say when the gate runs and what else runs, such as e2e. Give them to every subagent that builds or reviews. Never ask to merge on red: fix it test-first, or stop and say what fails.

## 6. Review

After each batch, have the change reviewed by a subagent on the most capable model, with the diff against main, the ticket, its plan and the authority's invariants.

- Fix its Critical and Important findings test-first, in one pass, then run the gate again.
- Every other finding becomes its own Backlog ticket with `create_ticket`, tagged `review`, or is dropped with its reason in the work log. Never a follow-up bucket.

## 7. Decide

- A choice the ticket, its plan, its decisions and the authority (the project's CLAUDE.md or AGENTS.md and the specs it names) don't settle, and that you can make within the authority, is a ruling: record it with `ask_decision`, kind ruling, with your answer and a one-line note. The owner can overrule it.
- A choice that is the owner's is a question: `ask_decision`, kind question, the project, the tickets, the options with their trade-offs, the label you recommend in recommended and why in recommendation.
- A hard stop is always a question: anything destructive (deleting data, branches or worktrees you didn't make, rewriting history), a change to an authority document, and every action the Hard stops section lists (it may say none), which waits for the owner's yes. Only the owner's words in the Hard stops section, beside the two that always hold, add to them.
- After asking a question, wait for its answer: `heartbeat` with lease_minutes 120 every claim you hold, then run `vaquero wait ID --timeout 90m --agent NAME` as a background command, with ID the decision's id, or where you can't, call the `wait` tool with decisions set to the id, again each time it answers done false. Renew the claims on every wake and wait again on exit 4 (step 2). Then go on with the answer. A withdrawn question (`vaquero wait` exits 5) or exit 1: log it, report it and stop.

## 8. Ask to merge

- **Acceptance criteria**, before asking, for {{ticket}} and each sub-ticket the run holds: read it with `get_ticket`. Its description lists the criteria as AC-1, AC-2 and so on under "Acceptance criteria", and its `criteria` count (done of total) is there when it has any. For each one still open, either mark it met with `update_criterion` (ticket, criterion such as AC-3, state met, evidence): a test as `path:Name`, the test that proves it, such as `internal/core/criteria_test.go:TestSetCriterionRules`, or a commit's sha from the run's branch; add a note when no test fits. Or leave it open and say why with `log_work`. Mark only what the committed work shows; never waive a criterion (only the owner waives), and leave alone one the owner marked. A ticket with no criteria needs nothing here.
- Commit everything first: Vaquero pins the run's branch head when the approval is asked, and that commit is what gets merged.
- **CI on the branch**, when the Merge section names a CI workflow (`- CI: FILE`): once the gate passed and everything is committed, push the run's branch to the project's remote (as `list_projects` shows it; origin when none is set) with `git push --no-follow-tags {remote} refs/heads/{branch}:refs/heads/{branch}`, always that explicit refspec and `--no-follow-tags` (so no tag goes with it, whatever `push.followTags` says), never with a force flag and never any other branch. When {branch} is the project's main branch or starts with `refs/`, push nothing: stop and ask the owner. When the Hard stops section names pushing, ask the owner before the push and wait for the yes. Then run `gh workflow run FILE --ref {branch}`, find that run with `gh run list --workflow FILE --branch {branch} --limit 1 --json databaseId,headSha,url` (its headSha must be the branch's head; until it shows, wait a minute, as a background `sleep 60`, and read again, at most five times), `heartbeat` with lease_minutes 120 every claim you hold, and wait for it with `gh run watch ID --exit-status` as a background command; renew the claims when it ends. Ask for the merge only once that CI run passed at the branch's head, naming the CI run's url in the question. When it fails, read why with `gh run view ID --log-failed`, fix it test-first (steps 4 to 6), and push and run CI again. When `gh` is missing or not signed in, the push is refused, or the run can't be found, say so and stop without asking. Without a CI item, there is no push.
- Check `list_decisions` (project, run set to {{ticket}}'s run, state open) for a merge approval you asked earlier (its asked_by is NAME). Once the branch's head isn't the approval's `head`, it is out of date: withdraw it with `withdraw_decision`. Never withdraw one someone else asked.
- Ask with `ask_decision`: kind approval, subject merge, the project, run {run} (the run's name), recommended Approve with why in recommendation, and a question that names the branch, its head commit and how many commits it has past main, and the passing CI run when there is one, such as "Merge vaq-12-icons-on-cards at 1a2b3c4 (5 commits)? CI passed: URL". Leave the tickets out, so it names the run's tickets that aren't done or cancelled, and leave the options out to offer Approve and Request changes. Vaquero keeps the branch's head in the approval's head and moves the run's tickets to In review; a refusal (the branch can't be read, or the run is merged already) stops this prompt: say why.
- Wait for the answer: `heartbeat` with lease_minutes 120 every claim you hold, then run `vaquero wait ID --timeout 90m --agent NAME` as a background command, or where you can't, call the `wait` tool with decisions set to the id until done is true. Renew the claims on every wake and wait again on exit 4 (step 2).

## 9. Merge

- **Approve, not held:** merge, as below.
- **Approve (held)**, as `vaquero wait` prints it, or held true from the `wait` tool or `list_decisions`: it is on hold until the owner's Go. Read the approval with `list_decisions` first: the Go may already have come. Only while its held is true, `heartbeat` with lease_minutes 120 every claim you hold, then run `vaquero wait --for-me --timeout 30m --agent NAME` as a background command; it wakes when the owner presses Go, and a Go pressed before it started is caught by the next read. On every wake (exit 0 or 4) renew the claims (step 2) and read the approval with `list_decisions` again. Once held is false, merge. Never merge while it is held.
- **Request changes**, or an answer in words (typed text, even "Approve", never approves): read the answer and its note, revise (steps 4 to 6), and ask again (step 8). The run's tickets stay In review while you revise; if this session ends first, a later session takes this up from the work log (step 1).
- **Withdrawn** (`vaquero wait` exits 5): log it and stop, with no merge.
- **Exit 1** from `vaquero wait`: the server can't be reached or refused; report the message and the decision's id, and stop.

To merge, in the repository's main checkout, never in a worktree:

- Check first: the checkout is on the main branch, `git status --porcelain --untracked-files=no` is empty, and the branch's head (`git rev-parse {branch}`) is still the commit in the approval's head, as `list_decisions` shows it. If any of that fails, stop and say so in the terminal; never stash, reset or check out anything there.
- Run the merge the Merge section names: for `merge`, `git merge --no-ff --no-edit {branch}`; for `fast-forward`, `git merge --ff-only {branch}`. Never push, never tag.
- If the merge doesn't finish cleanly (it stops on conflicts, or git refuses), run `git merge --abort` to undo this merge and nothing else, log it with `log_work`, and stop: say so in the terminal and in the report. A fast-forward that git refuses (main moved past the branch) is a merge that didn't finish: stop the same way, and `git merge --abort` is only needed if git left a merge half done. Never resolve conflicts in the main checkout and never commit there; what the owner approved is the branch as asked.
- Move no ticket yourself. Log the merge commit with `log_work`, and remove the worktree with `git worktree remove .claude/worktrees/{branch}`.
- Read the run with `get_run` until its state is merged: Vaquero's sweep sees the approved commit in main within a minute and moves the run's tickets to Done. Between reads wait a minute: run `sleep 60` as a background command, or use your harness's own wait. Read it at most five times; if it still isn't merged, say so in the report (with its note or git_problem) and leave the tickets where they are.
- Give up every claim you still hold with `unclaim_ticket` (a ticket Vaquero moved to Done has no claim left).

## 10. Report

This prompt never merges, tags or pushes without that answered approval, and never answers a decision (only the owner does). Report:

- the branch, and the merge commit or why there is none;
- the run, its state, and its tickets' statuses (Vaquero moved them);
- the rulings you made, and any questions still open, with their ids.
