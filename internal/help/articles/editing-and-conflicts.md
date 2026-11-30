---
title: Editing and conflicts
section: using
summary: How Vaquero keeps two people, or a person and an agent, from overwriting each other's changes.
order: 3
---
## Versions

Every ticket has a version number that rises each time the ticket changes. A ticket's page remembers the version it was opened at, and every change made on it (a field chosen from the field bar, the title, the description) is sent with that version. There is no edit form: each field is changed where it shows.

## When someone else saved first

If the ticket changed after your page read it (someone saved it, or a tag change in project settings), your change is refused and nothing is saved. A toast says "This ticket changed since you opened it.", and the field bar shows the ticket as it is now, so you see their change rather than overwrite it. Choose again if you still want yours. The page follows changes as they happen, so this mostly comes up when two changes land at once.

A description you are writing stays open with your text when its save is refused, with "This ticket changed since you opened it." above the box until you save or cancel; it then carries the current version, so saving again replaces the other change knowingly. Under the note, Current description opens the description as it is now, so you can see what changed before you save. Cancel or Escape then asks "Discard your changes?" first, since your text isn't saved.

The description and your own comments open when you click their text (see [Editing a ticket](/help/projects-and-tickets#editing-a-ticket)). A box you have typed in never closes without asking: Escape and Cancel ask "Discard your changes?", and changes made elsewhere meanwhile, such as an agent moving the ticket or commenting, refresh the rest of the page without touching the box, its text or its cursor.

A title you are editing stays open with your text too, with the current title under it, and it stays open while other parts of the page change; Enter then replaces the title knowingly, and Escape puts back the current one.

Comments don't change a ticket's version, so a new comment never blocks your edit.

## Only what you change

An edit changes only the fields it names. From the command line or the API, sending just a new priority leaves the title, tags and everything else as they are. Tags can be added or removed one at a time without replacing the list.

## From scripts and agents

Read the ticket and note its `version`. Send that version with your change (`--version` on the command line, `"version"` in the API). If someone changed the ticket in between, or a tag change in project settings did, the change is refused: the API answers `409` with the ticket as it is now, and the command line exits with code 3 and prints it. Read it, decide, and try again. Without a version, a change always applies. See [The command line](/help/cli#exit-codes) and [The API](/help/api#errors).
