---
title: Runs
section: api-and-agents
summary: What a run is, its four states and how each is read, how a merge approval moves its tickets, and how a release names the runs it covers.
order: 6
---
A run is a named set of a project's tickets, worked on one branch and merged together. An agent makes one when it starts the work (`create_run`, or `vaquero run new KEY NAME`), adds each ticket as it starts it, and asks for approval to merge it. Runs work the same with the [agent workflow](/help/agent-workflow) on or off, and a run makes no ticket more or less ready.

Vaquero never merges, tags or pushes. It reads the project's repository, as [repositories](/help/repositories) describes, and the merge and the tag are made by whoever does them.

## Making a run

A run's name is lower-case letters, digits and hyphens, at most 40; it is taken in any case and kept in lower case, and unique within its project. Its branch is the name unless you give one, and two unmerged runs of a project can't share a branch. A ticket's later runs, once an earlier one is merged and the ticket reopened, are named `vaq-12-2`, `vaq-12-3` and so on, on a branch that starts with the run's name; the work prompt makes them. A ticket is in at most one unmerged run, a design-tier ticket is planned and not run, and a run holds at most 100 tickets. A ticket that joins a run from Backlog or Todo moves to the project's first In progress status; it isn't assigned or claimed.

Any agent or the owner may remove an unmerged run, with `vaquero run delete KEY NAME` or `DELETE /api/v1/projects/{key}/runs/{name}`; its tickets stay where they are. A ticket in an unmerged run can't be moved to another project until it leaves the run.

## States

A run is in one of four states, checked in this order:

- **Released.** A release approval naming the run was answered Approve, its version tag exists in the repository, and the tag contains the run's merged commit. An annotated tag counts.
- **Merged.** The commit a merge approval pinned reached the main branch.
- **In review.** A merge approval is open or approved but not yet in main, or every ticket in the run that isn't cancelled is In review or Done.
- **Working.** Anything else.

The first two come from git, so they need the project's repository: without one, or when git can't be read, a run is never Released, and is Merged only once Vaquero has recorded the merge. The run's answer then says "Can't check the branch: why." instead of failing. An approved commit that isn't in main yet reads "Approved at 1a2b3c4; not in main yet."; one that a force-push removed from the branch also says "The approved commit 1a2b3c4 isn't on run-w any more." and only asking again pins the new head.

## Follow the run

A run's tickets follow it:

- Asking a merge approval on a run moves its Backlog, Todo and In progress tickets to the first In review status, and the approval records the commit on the branch.
- Once the approved commit is in main, Vaquero records the merge within a minute and moves the tickets the approval named that aren't Done or cancelled to the first Done status. It happens once: a ticket you later move out of Done stays where you put it.
- An approval that is answered Approve but held waits for the owner's Go before any of this.

## Merge and release approvals

A merge approval names one run (`run`) and covers all of its open tickets: leave the tickets out (any other list is refused with "A merge approval covers all of run-w's open tickets; leave the tickets out."). It pins the run's branch head when it is asked, and an Approve is refused if the branch moved or can't be read since ("run-w's branch moved since this was asked; ask again."). While it is open, the run's tickets and branch can't change and the run can't be removed ("Withdraw run-w's merge approval first."). Once it is approved, held or not, the same holds while the approved commit is on the run's branch or already in main and Vaquero hasn't recorded the merge ("run-w's merge is approved; it can't change until the merge is in main."), so deleting the branch after merging it changes nothing. The run is released once Vaquero records the merge (a held approval after its Go); when a new merge approval on it is answered Request changes; or when the approved commit is neither on the branch nor in main: the branch was deleted without merging that commit (after a squash merge, say) or force-pushed past it. Without git or a repository nothing can record the merge, so nothing holds the run. A repository that can't be read keeps the hold, since the merge may still be recorded; clear the project's repository path to lift it. Only the Approve option approves: typed text that reads Approve is refused with "Choose Approve."

A release approval names a version tag (`tag`, such as v0.1.11) and the merged runs it covers (`runs`, 1 to 50). It pins each run's merged commit. Vaquero reads the tag from the repository once you have made it with your release steps; a tag that points before a run's merge leaves the run Merged.

## The runs pages

Runs is in the sidebar and the project's top bar, between List and Docs, and `g r` opens it. The list shows the project's open runs first, newest first, then the merged ones folded (the newest 200, with "Showing the newest 200." when there are more). Each row has the run's name, state, ticket count, branch, who made it and when. With no run it says "No runs yet." and "Runs come from the work prompt."

A run's page shows its branch, who made it and the live agent sessions working on that branch; its tickets with status, planned tier and the models their changes report; its merge and release approvals (an open one is a card you answer there); its commits; and its work log, every ticket's entries together, newest first. Consecutive entries on one ticket by one author are one line with a count, opened on demand. A ticket whose reported model isn't the tier map's for its tier says "planned heavy; worked by claude-sonnet-5-5"; one with no reported model says "model not reported".

The pages show tickets, approvals and the work log straight from the database. The state, the approved-commit notes and the commits are read from the repository once the page has loaded: until then the state reads "…". Without a repository, or when git can't be read, the state's place says "Can't check the branch: why." and the rest stays. While a run is unmerged the commits are the branch's commits past main ("No commits on run-w past main." when there are none); once it is merged they are its tickets' commits on main, for the first 20 tickets ("Showing the commits of the first 20 tickets.").

## Audits

Below the runs, an Audits section shows when each kind of audit (QA, Hygiene, Continuity, Docs) last ran: "Last ran 2 days ago by claude · a1b2c3d · 2 tickets" (the commit it looked at and the tickets it filed), or "Never run." History → opens the project's Activity filtered to Runs and audits. The section shows when the project's agent workflow is on, or once it has any audit record.
