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

Take {{ticket}} from its approved plan to a merge the owner approved: claim it, build it test-first in a new worktree on a branch of its own, pass the project's gate, have it reviewed, ask the owner to approve the merge, and merge only on that approval. A ticket with open sub-tickets is an epic: its sub-tickets are built one after another on the epic's one branch, and the epic has one merge approval. Work the steps in order.

Everything you record goes into Vaquero through its tools. Anything only the owner can decide is asked as a Vaquero decision, never left in the chat. NAME below is your agent's name, as `get_me` shows it.

These rules hold at every step:

- This prompt never merges, tags or pushes without an answered approval: a merge approval of {{ticket}} that you asked, answered Approve, and not on hold. Even then it merges locally and never pushes, never tags.
- It never takes a branch or a worktree another live session holds.
- It keeps nothing in the repo but the work itself: never write a copy of the plan, a ledger or scratch notes into the repo or a worktree. The plan is the Vaquero plan (`get_plan`), rulings are Vaquero rulings (`ask_decision`), and progress is the ticket's work log (`log_work`).
- It never stashes, resets, rebases or deletes anything it didn't make, and never rewrites history.

At the start, call `list_sessions` and check shared_with on the row marked current (your own session); if it isn't empty, stop and ask the owner in the terminal: continue or stop?

On any warning from Vaquero that another live session shares this branch or this worktree (the note at the start of your session, shared_with on your own session, or a warning on a claim's answer), stop and ask the owner in the terminal: continue or stop? Ask before you claim, edit files or branch, and wait for the answer. Stop ends this session's work.

## 1. Read

- Read {{ticket}} with `get_ticket`: its title, description, every comment, status, sub-tickets, links (what blocks it), references, tier, model, claim and, with the project's agent workflow on, its readiness. The project's key is the part of the key before the dash. If `get_ticket` refuses the ticket, stop and say why.
- Read its plan with `get_plan`; a sub-ticket without a plan of its own is built from its epic's. The approved plan is what you build. Read each reference to a repo path with `read_file`, and open URL references too.
- Read the rulings and answers already given with `list_decisions` (ticket {{ticket}}), and the open questions, so you don't ask one twice. An answered decision binds the work.
- Read its work log with `list_work_log`: what an earlier session did. A ticket already in progress resumes from it: don't redo what an entry says is done, and pick up the branch and worktree it names.
- Read the project with `list_projects`: its agent workflow switch, its tier map, and its repository (path and main branch). With no repository set, say so and stop.

Then decide whether it can be worked:

- **A todo** must read ready. With the workflow on, that is its readiness. A ticket reading "Approved, on hold. Press Go." waits for the owner's Go: run `vaquero wait --ready {{ticket}} --agent NAME` as a background command (where you can't, call the `wait` tool with ready set to {{ticket}}, again each time it answers done false), then read it again. Any other reason stops this prompt: say the reason and its action (ask, or ask again), and that planning is the `plan` prompt's job (`vaquero workflow plan --ticket {{ticket}}`).
- **An epic** (open sub-tickets) must read ready itself, and none of its open sub-tickets may give a readiness reason. Each open sub-ticket's blockers must be done, or be sub-tickets of the same epic. Otherwise say which sub-ticket and why, and stop.
- **In progress** with no live claim is resumed from its work log. A live claim someone else holds stops this prompt: say who holds it.
- **Any other status** (backlog, in review, done, cancelled): say so and stop.
- **Tier design** is planning work, not code: say so and stop.

## 2. Claim

- Claim {{ticket}} with `claim_ticket`, lease_minutes up to 120. A claim moves a todo to In progress. A refused claim means someone else holds it: say who and stop. For an epic, claim the epic now and each sub-ticket with `claim_ticket` as you start it.
- Renew every claim you hold with `heartbeat` before its lease ends, and between long steps (the gate, a subagent's work).
- Say what you are doing with `set_doing` at each step, one short line such as "VAQ-12: running the gate".
- At each step's end, append one line to the work log of the ticket the step was for with `log_work`: what was done, the tests you wrote by name, the gate's result, and the branch and its head. That line is what a later session resumes from.
- Comments, with `create_comment`, are only for questions and discussion, never for progress.
- When you stop, at the end or early, log why with `log_work` and give up every claim you hold with `unclaim_ticket`.

## 3. Branch

- The branch is the ticket's key in lower case, a dash, and a few lower-case words from its title: VAQ-12 "Show icons on cards" is vaq-12-icons-on-cards. An epic whose title starts "Run X:" runs on run-x; any other epic is named like a ticket.
- Before branching, call `list_sessions`: a live session other than yours already on that branch, or in that worktree, stops this prompt. Ask the owner in the terminal what to do, and take neither.
- Always work in a new worktree. In the repository's main checkout (the project's repository path), make it from the main branch's head with `git worktree add .claude/worktrees/{branch} -b {branch} {main}`, with {main} the project's main branch, and do all the work there. When the work log names a branch for this ticket that exists, check out that branch into a new worktree instead (`git worktree add .claude/worktrees/{branch} {branch}`), or work in its worktree if one is still there.
- A tree with changes no work log entry explains stops this prompt, whether it is the checkout you start in or a worktree you resume: say what is uncommitted, and never stash, reset or check out over it.

## 4. Build

- Build test-first: for each part of the plan, write the failing test, watch it fail, make the change, and watch it pass.
- Build on the ticket's tier. Tier design stops this prompt: that is planning work. For light, standard and heavy, the model is the ticket's own model when it names one, else the one the project's tier map names for that tier in this harness (an empty tier counts as standard). When that isn't this session's model, delegate the building to a subagent on that model: give it the ticket, the plan, the worktree and these rules. It doesn't commit and never touches Vaquero; you do both.
- Commit in the worktree in the project's commit format, naming the ticket's key in parentheses, (VAQ-12), so `list_commits` finds the commits. Commit only the files you changed, by name.
- **An epic:** build its open sub-tickets in order of their blockers, then priority, Urgent first, in batches of at most three; a heavy-tier sub-ticket is a batch of its own. A sub-ticket blocked only by sub-tickets this run already built counts as unblocked. Claim each as it starts, and log its work on it.

## 5. Gate

Run the project's gate, as the project's CLAUDE.md or AGENTS.md names it, in the worktree after each batch and before asking to merge. When neither names one, ask the owner which command it is (step 7) and wait for the answer. Never ask to merge on red: fix it test-first, or stop and say what fails.

## 6. Review

After each batch, have the change reviewed by a subagent on the most capable model, with the diff against main, the ticket, its plan and the authority's invariants.

- Fix its Critical and Important findings test-first, in one pass, then run the gate again.
- Every other finding becomes its own Backlog ticket with `create_ticket`, tagged `review`, or is dropped with its reason in the work log. Never a follow-up bucket.

## 7. Decide

- A choice the ticket, its plan, its decisions and the authority (the project's CLAUDE.md or AGENTS.md and the specs it names) don't settle, and that you can make within the authority, is a ruling: record it with `ask_decision`, kind ruling, with your answer and a one-line note. The owner can overrule it.
- A choice that is the owner's is a question: `ask_decision`, kind question, the project, the tickets, the options with their trade-offs, the label you recommend in recommended and why in recommendation.
- A hard stop is always a question: anything destructive (deleting data, branches or worktrees you didn't make, rewriting history), or a change to an authority document.
- After asking a question, wait for its answer: run `vaquero wait ID --agent NAME` as a background command, with ID the decision's id, or where you can't, call the `wait` tool with decisions set to the id, again each time it answers done false. Then go on with the answer. A withdrawn question (`vaquero wait` exits 5) or exit 1: log it, report it and stop.

## 8. Ask to merge

- Check `list_decisions` for an open merge approval of {{ticket}} that you asked earlier (its asked_by is NAME). Once the branch has moved on it is out of date: withdraw it with `withdraw_decision`. Never withdraw one someone else asked.
- Ask with `ask_decision`: kind approval, subject merge, the project, tickets {{ticket}}, recommended Approve with why in recommendation, and a question that names the branch, its head commit and how many commits it has past main, such as "Merge vaq-12-icons-on-cards at 1a2b3c4 (5 commits)?". Leave the options out to offer Approve and Request changes.
- Move {{ticket}} with `move_ticket` to In review, and for an epic each sub-ticket you built.
- Wait for the answer: run `vaquero wait ID --agent NAME` as a background command, or where you can't, call the `wait` tool with decisions set to the id until done is true. A claim may lapse while you wait; a ticket in review keeps its status.

## 9. Merge

- **Approve, not held:** merge, as below.
- **Approve (held)**, as `vaquero wait` prints it, or held true from the `wait` tool or `list_decisions`: it is on hold until the owner's Go. Run `vaquero wait --for-me --agent NAME` as a background command; it wakes when the owner presses Go. Then read the approval again with `list_decisions` until held is false, and merge. Never merge while it is held.
- **Request changes**, or an answer in words: read the answer and its note, revise (steps 4 to 6), and ask again (step 8).
- **Withdrawn** (`vaquero wait` exits 5): log it and stop, with no merge.
- **Exit 1** from `vaquero wait`: the server can't be reached or refused; report the message and the decision's id, and stop.

To merge, in the repository's main checkout, never in a worktree:

- Check first: the checkout is on the main branch, `git status --porcelain` is empty, and the branch's head is still the commit the approval's question named. If any of that fails, stop and say so in the terminal; never stash, reset or check out anything there.
- Run `git merge --no-ff {branch}`. Never push, never tag.
- Move {{ticket}}, and for an epic each sub-ticket you built, to Done with `move_ticket`. Log the merge commit with `log_work`.
- Remove the worktree with `git worktree remove .claude/worktrees/{branch}`, and give up every claim with `unclaim_ticket`.

## 10. Report

This prompt never merges, tags or pushes without that answered approval, and never answers a decision (only the owner does). Report:

- the branch, and the merge commit or why there is none;
- the tickets moved, and to which status;
- the rulings you made, and any questions still open, with their ids.
