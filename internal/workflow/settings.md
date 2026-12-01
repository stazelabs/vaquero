# Workflow settings

This file tells Vaquero's workflow prompts how this repository is built, branched, committed, merged and kept. The prompts read it from main, through Vaquero, at the start of every run, and stop, changing nothing, while a section they use is missing or unfilled. A section is unfilled while it still holds a placeholder in angle brackets: replace each with your value, keep the headings as they are, and commit the file to main.

- Gate: one fenced code block holding the one command that must pass before a merge. Prose after the block is notes, quoted to whoever runs the gate.
- Branches: the branch pattern for a ticket and for an epic built as a run. `{key}` is the project key in lower case, `{number}` the ticket's number, `{slug}` a few lower-case words of its title joined by hyphens, and `{run}` the run's name. A ticket's pattern needs `{number}`.
- Commits: the subject line, with `{Area}`, `{summary}` and `{ticket}`; it must hold `({ticket})`, because Vaquero finds a ticket's commits by its key in parentheses. Any further list item is a trailer, written as Name: value, which goes into every commit as it stands.
- Merge: one word, merge (a merge commit, never fast-forwarded) or fast-forward (only when main can fast-forward). Squash and rebase aren't offered: Vaquero records a run's merge only when its approved head reaches main. An optional item, CI: FILE, names a GitHub Actions workflow (such as ci.yml) that the work prompt runs on the run's pushed branch, asking for the merge only once it passes.
- Hard stops: the actions that wait for your yes, in your words, or the word none. Anything destructive, and changing a document the work answers to, always wait, so they aren't listed here.
- Audits: how often each audit is due, every so many merged runs or so many days, whichever comes first; each is a whole number from 0 to 1000, and 0 turns that part off.

Text before the first section, and any `###` heading inside one, is context; the prompts read only the six sections.

## Gate

```
<the one command that must pass before a merge, such as make test>
```

<notes for whoever runs the gate, such as an extra check for a change to the web pages; delete this line when there are none>

## Branches

- Ticket: `<the branch for one ticket, such as {key}-{number}-{slug}>`
- Epic: `<the branch for an epic built as a run, such as {run}>`

## Commits

- Subject: `<the subject line, such as {Area}: {summary} ({ticket})>`
- <a trailer every commit ends with, such as Signed-off-by: Your Name; delete this line when there is none>

## Merge

<merge or fast-forward>

- CI: `<the GitHub Actions workflow run on the branch before a merge, such as ci.yml; delete this line when there is none>`

## Hard stops

- <an action that waits for your yes, such as pushing to the remote; or write none in place of the list>

## Audits

| Audit | Merged runs | Days |
|---|---|---|
| qa | <every so many merged runs, such as 3> | <or every so many days, such as 7> |
| hygiene | <every so many merged runs, such as 5> | <or every so many days, such as 14> |
| continuity | <every so many merged runs, such as 5> | <or every so many days, such as 14> |
| docs | <every so many merged runs, such as 5> | <or every so many days, such as 14> |
