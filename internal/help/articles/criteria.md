---
title: Acceptance criteria
section: using
summary: How Vaquero tracks a ticket's acceptance criteria: numbered items, each open, met or waived, with evidence checked against main.
order: 12
---
A ticket's acceptance criteria are the list under a heading named "Acceptance criteria" in its description, at any level and in any case. Vaquero tracks each item: it has a number, a state and the evidence that it was met. Nothing else in the description is read, and a list inside a code block isn't either.

## Numbers in the text

When you save a description that has the heading, Vaquero gives each item without a number the ticket's next one and writes it into the text, right after the bullet: `- AC-3: Exports include attachments`. Numbers are never reused. An item keeps its number when you edit or move it; if a save drops the numbers (an agent writing the whole text again), each item is matched to its old criterion by its words. An item whose number is gone from the text is removed, its history kept.

A criterion can be one line, or a Given/When/Then block on the lines under it:

    - AC-4: Export includes attachments
      Given a ticket with two attachments
      When the owner exports
      Then the archive holds both files

Write plain items, without checkboxes. A list written as a task list before criteria were tracked is taken up on the ticket's next description save: a ticked item becomes met, with the note "Checked in the text before criteria were tracked.", and the box is dropped as the number goes in.

## States

- **Open**: not yet shown to be met. Every new criterion starts open.
- **Met**: marked with at least one piece of evidence, a note on its own included ("Add evidence: a test, a commit, a review or a note."). An agent or you can mark one met.
- **Waived**: not needed after all. Only the owner waives a criterion, acting directly, and says why in a note.

You, or the agent that marked it, can reopen a criterion. When a met or waived criterion's words change, it goes back to open: its evidence was for the old words. Marking a criterion doesn't change the ticket's version, so an agent's evidence never makes your open edit stale.

## Evidence

- A **test**, as `path:Name`, such as `internal/core/criteria_test.go:TestSetCriterionRules`. It is checked when the file on the main branch has the name as a whole word, so `TestExport` isn't found in `TestExportAll`.
- A **commit**, by its hash. It is checked when the main branch has it.
- A **review**, by a decision's id in the ticket's project. It is checked when the decision was answered Approve.
- A **note**, any text. A note is always checked.

Checks are worked out when you read the criteria, so a test or commit merged later reads as checked with no new save. Evidence that isn't checked yet ("Not on main yet.", "No repository set.") still counts toward met. So does a review whose decision stayed in the old project when the ticket moved: it reads "Its decision is in another project."

## Moving with open criteria

Moving a ticket to an in-review or done status while some of its criteria are open goes through, with a warning: "2 of 5 acceptance criteria aren't met." The board card shows how many are met or waived, such as 3/5, and the ticket page's count says "3 of 5 met or waived" once any is waived. On a [run](/help/runs), the merge approval card and the run page add one line for each ticket with open criteria, such as "VAQ-12: 2 of 5 acceptance criteria aren't met." They never block the merge.

A Markdown spec's file page lists the tickets that reference each heading, with their criteria counts. See [repositories](/help/repositories).

## From the command line, the API and agents

- `vaquero criteria TICKET` lists them with their evidence checked; `vaquero criterion met`, `reopen` and `waive` change one. See [the command line](/help/cli).
- `GET /api/v1/tickets/{ticket}/criteria` and `POST /api/v1/tickets/{ticket}/criteria/{n}`; a ticket's answer carries `criteria: {"done", "total"}` when it has any. See [the API](/help/api).
- The MCP tool `list_criteria` reads a ticket's criteria with evidence checked; `update_criterion` marks one met or reopens it, and `bulk_update` items take `criteria`. See [MCP](/help/mcp).
