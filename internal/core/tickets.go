package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// TicketInput is every editable field of a ticket.
type TicketInput struct {
	Title, Body string
	StatusID    string   // "" means the project's first status in category todo
	Priority    int64    // 0 none, 1 urgent, 2 high, 3 medium, 4 low
	AssigneeID  string   // "" for none
	ParentID    string   // "" for none
	MilestoneID string   // "" for none
	Tags        []string // names; created as needed
	Tier        string   // one of Tiers, "" for none
	Model       string   // an exact model id, "" for the tier map's choice
	DraftID     string   // the new-ticket form's draft: its pending files are attached (CreateTicket only)
}

// positionStep spaces tickets within a status column so later drags can
// insert between neighbours.
const positionStep = 1024

// ticketFields is a validated TicketInput plus what the event payload names.
type ticketFields struct {
	TicketInput
	status    gen.Status
	assignee  string // name, "" for none
	parentKey string // "VAQ-3", "" for none
	milestone string // name, "" for none
	tags      []gen.Tag
}

// SameTag reports whether two tag names are one tag: equal after NFC
// normalisation and Unicode case folding (SQLite's NOCASE folds only ASCII).
func SameTag(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

// normTags trims tag names, puts them in NFC and drops blanks and
// case-insensitive repeats, keeping the first spelling.
func normTags(f fields, names []string) []string {
	var out []string
	for _, n := range names {
		n = norm.NFC.String(strings.TrimSpace(n))
		if n == "" || slices.ContainsFunc(out, func(o string) bool { return SameTag(o, n) }) {
			continue
		}
		if hasFormat(n) {
			f.add("tags", controlMsg)
		} else if len([]rune(n)) > 40 {
			f.add("tags", "Keep each tag under 40 characters.")
		}
		out = append(out, n)
	}
	return out
}

// checkTicket validates in for a ticket in project p. ticketID is the
// ticket being updated ("" when creating). It reads only; tags are created
// later, after every check has passed.
func checkTicket(ctx context.Context, q *gen.Queries, p gen.Project, ticketID string, in TicketInput) (ticketFields, error) {
	f := fields{}
	tf := ticketFields{TicketInput: in}
	// Titles and descriptions are stored in NFC, as search reads them.
	tf.Title = lineText(f, "title", norm.NFC.String(in.Title), 200, "Enter a title.", "Keep the title under 200 characters.")
	tf.Body = strings.TrimRight(norm.NFC.String(in.Body), " \t\r\n")
	if hasControl(tf.Body) {
		f.add("body", controlMsg)
	} else if len([]rune(tf.Body)) > 100000 {
		f.add("body", "Keep the description under 100,000 characters.")
	}
	tf.Tags = normTags(f, in.Tags)
	if in.Priority < 0 || in.Priority > 4 {
		f.add("priority", "Choose a priority.")
	}
	tf.Tier, tf.Model = checkTier(f, in.Tier, in.Model)

	statuses, err := q.ListStatuses(ctx, p.ID)
	if err != nil {
		return tf, fmt.Errorf("list statuses: %w", err)
	}
	if in.StatusID == "" {
		i := slices.IndexFunc(statuses, func(s gen.Status) bool { return s.Category == "todo" })
		if i < 0 {
			return tf, errors.New("project has no todo status")
		}
		tf.status = statuses[i]
	} else if i := slices.IndexFunc(statuses, func(s gen.Status) bool { return s.ID == in.StatusID }); i >= 0 {
		tf.status = statuses[i]
	} else {
		f.add("status", "Choose a status from this project.")
	}
	tf.StatusID = tf.status.ID

	if in.AssigneeID != "" {
		a, err := q.GetActor(ctx, in.AssigneeID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			f.add("assignee", "Choose someone from the list.")
		case err != nil:
			return tf, fmt.Errorf("get assignee: %w", err)
		default:
			tf.assignee = a.Name
		}
	}

	if in.MilestoneID != "" {
		m, err := q.GetMilestone(ctx, in.MilestoneID)
		switch {
		case errors.Is(err, sql.ErrNoRows) || err == nil && m.ProjectID != p.ID:
			f.add("milestone", "Choose a milestone from this project.")
		case err != nil:
			return tf, fmt.Errorf("get milestone: %w", err)
		default:
			tf.milestone = m.Name
		}
	}

	if in.ParentID != "" {
		if err := checkParent(ctx, q, f, p, ticketID, in.ParentID, &tf); err != nil {
			return tf, err
		}
	}
	return tf, f.err()
}

// checkParent refuses a parent that is the ticket itself, one of its
// sub-tickets (at any depth), missing, or in another project.
func checkParent(ctx context.Context, q *gen.Queries, f fields, p gen.Project, ticketID, parentID string, tf *ticketFields) error {
	if parentID == ticketID {
		f.add("parent", "A ticket can't be its own parent.")
		return nil
	}
	parent, err := q.GetTicket(ctx, parentID)
	if errors.Is(err, sql.ErrNoRows) {
		f.add("parent", "Choose an existing ticket as the parent.")
		return nil
	}
	if err != nil {
		return fmt.Errorf("get parent: %w", err)
	}
	if parent.ProjectID != p.ID {
		f.add("parent", "The parent must be in the same project.")
		return nil
	}
	if ticketID != "" {
		up, err := q.ListAncestorIDs(ctx, parentID)
		if err != nil {
			return fmt.Errorf("parent ancestors: %w", err)
		}
		if slices.Contains(up, ticketID) {
			f.add("parent", "That ticket is a sub-ticket of this one.")
			return nil
		}
	}
	tf.parentKey = TicketKey{Project: p.Key, Number: parent.Number}.String()
	return nil
}

// upsertTags creates any missing tags and returns them all, sorted by name.
func (c *Core) upsertTags(ctx context.Context, q *gen.Queries, names []string) ([]gen.Tag, error) {
	tags := make([]gen.Tag, 0, len(names))
	known, err := q.ListTags(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tags: %w", err)
	}
	for _, n := range names {
		// An existing tag that differs only by Unicode case or
		// normalisation is the same tag, and keeps its spelling.
		if i := slices.IndexFunc(known, func(k gen.Tag) bool { return SameTag(k.Name, n) }); i >= 0 {
			tags = append(tags, known[i])
			continue
		}
		t, err := q.UpsertTag(ctx, gen.UpsertTagParams{ID: idgen.New(), Name: n, CreatedAt: timefmt.Format(c.Now())})
		if err != nil {
			return nil, fmt.Errorf("upsert tag: %w", err)
		}
		known = append(known, t)
		tags = append(tags, t)
	}
	sortTags(tags)
	return tags, nil
}

// sortTags orders tags by name, folding case the same way for stored and
// new tags (SQLite's NOCASE folds only ASCII, so its order can't be compared
// with Go's).
func sortTags(tags []gen.Tag) {
	slices.SortFunc(tags, func(a, b gen.Tag) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
}

func tagNames(tags []gen.Tag) []string {
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = t.Name
	}
	return out
}

func (c *Core) nextPosition(ctx context.Context, q *gen.Queries, statusID string) (float64, error) {
	max, err := q.MaxPositionInStatus(ctx, statusID)
	if err != nil {
		return 0, fmt.Errorf("max position: %w", err)
	}
	return max + positionStep, nil
}

// CreateTicket adds a ticket to a project, numbering it next. With
// in.DraftID it also attaches that draft's pending files (by's, in this
// project; see AddPendingAttachment), in the same transaction and event.
func (c *Core) CreateTicket(ctx context.Context, by, projectID string, in TicketInput) (gen.Ticket, error) {
	return c.createTicket(ctx, by, projectID, 0, in)
}

// ImportTicket is CreateTicket for an import that keeps the number the
// ticket had in another tracker (vaquero import linear), so branch names and
// commit references naming it still resolve. The number must be above every
// number the project has given (deleted and moved tickets' included);
// numbering goes on after it, and the numbers it skips are never given.
// Imports send their tickets in ascending order. Ruling N-R11: the number
// is at most MaxTicketNumber, and only the owner acting directly chooses
// one (an agent acting for the owner is its own actor).
func (c *Core) ImportTicket(ctx context.Context, by, projectID string, number int64, in TicketInput) (gen.Ticket, error) {
	switch {
	case number < 1:
		return gen.Ticket{}, invalid("number", "Give a ticket number of 1 or more.")
	case number > MaxTicketNumber:
		return gen.Ticket{}, invalid("number", "Use a number of 1,000,000,000 or less.")
	}
	return c.createTicket(ctx, by, projectID, number, in)
}

// MaxTicketNumber is the highest number ImportTicket gives.
const MaxTicketNumber = 1_000_000_000

// createTicket is CreateTicket with number, or the next number when it is 0.
func (c *Core) createTicket(ctx context.Context, by, projectID string, number int64, in TicketInput) (gen.Ticket, error) {
	var t gen.Ticket
	err := c.tx(ctx, func(q *gen.Queries) error {
		p, err := q.GetProject(ctx, projectID)
		if err != nil {
			return notFound(err, "get project")
		}
		if p.ArchivedAt.Valid {
			return invalid("project", "Restore this project to add tickets.")
		}
		tf, err := checkTicket(ctx, q, p, "", in)
		if err != nil {
			return err
		}
		tags, err := c.upsertTags(ctx, q, tf.Tags)
		if err != nil {
			return err
		}
		num, err := c.ticketNumber(ctx, q, by, p, number)
		if err != nil {
			return err
		}
		pos, err := c.nextPosition(ctx, q, tf.StatusID)
		if err != nil {
			return err
		}
		now := timefmt.Format(c.Now())
		t, err = q.CreateTicket(ctx, gen.CreateTicketParams{
			ID: idgen.New(), ProjectID: p.ID, Number: num, Title: tf.Title, Body: tf.Body,
			StatusID: tf.StatusID, Priority: tf.Priority, AssigneeID: nullString(tf.AssigneeID),
			ParentID: nullString(tf.ParentID), MilestoneID: nullString(tf.MilestoneID),
			Position: pos, CreatedBy: by, CreatedAt: now, UpdatedAt: now, StatusChangedAt: now,
			Tier: tf.Tier, Model: tf.Model,
		})
		if err != nil {
			return fmt.Errorf("create ticket: %w", err)
		}
		if body, _, err := c.markCriteria(ctx, q, by, t, t.Body, number != 0, true); err != nil {
			return err
		} else if body != t.Body {
			if err := q.SetCreatedTicketBody(ctx, gen.SetCreatedTicketBodyParams{Body: body, ID: t.ID}); err != nil {
				return fmt.Errorf("mark criteria: %w", err)
			}
		}
		if t, err = q.GetTicket(ctx, t.ID); err != nil {
			return fmt.Errorf("reload ticket: %w", err)
		}
		for _, tag := range tags {
			if err := q.AddTicketTag(ctx, gen.AddTicketTagParams{TicketID: t.ID, TagID: tag.ID}); err != nil {
				return fmt.Errorf("tag ticket: %w", err)
			}
		}
		payload := TicketCreatedPayload{Title: t.Title}
		if number == 0 { // ImportTicket takes no draft
			if payload.Attachments, err = claimDraft(ctx, q, by, p.ID, t.ID, in.DraftID); err != nil {
				return err
			}
		}
		return c.emit(ctx, q, by, EvTicketCreated, p.ID, t.ID, payload)
	})
	return t, err
}

// ticketNumber takes the project's next number, or number when it isn't 0
// and no number at or above it was given yet.
func (c *Core) ticketNumber(ctx context.Context, q *gen.Queries, by string, p gen.Project, number int64) (int64, error) {
	if number == 0 {
		num, err := q.NextTicketNumber(ctx, p.ID)
		if err != nil {
			return 0, fmt.Errorf("next number: %w", err)
		}
		return num, nil
	}
	owner, err := byOwner(ctx, q, by)
	if err != nil {
		return 0, err
	}
	if !owner {
		return 0, invalid("number", "Only the owner chooses a ticket's number.")
	}
	n, err := q.TakeTicketNumber(ctx, gen.TakeTicketNumberParams{Next: number + 1, ID: p.ID})
	if err != nil {
		return 0, fmt.Errorf("take number: %w", err)
	}
	if n == 0 {
		return 0, invalid("number", fmt.Sprintf("%s-%d is taken or was used before; %s numbers new tickets from %d.", p.Key, number, p.Key, p.NextNumber))
	}
	return number, nil
}

// UpdateTicket replaces every editable field of a ticket, its tag set
// included. A ticket whose status changes moves to the end of the new
// status's column. An update that changes nothing writes nothing.
func (c *Core) UpdateTicket(ctx context.Context, by, ticketID string, in TicketInput) (gen.Ticket, error) {
	return c.PatchTicket(ctx, by, ticketID, in.Patch(), 0)
}

// ticketView is a stored ticket in the shape checkTicket returns, so the
// two can be compared field by field.
func (c *Core) ticketView(ctx context.Context, q *gen.Queries, p gen.Project, t gen.Ticket) (ticketFields, error) {
	in := TicketInput{
		Title: t.Title, Body: t.Body, StatusID: t.StatusID, Priority: t.Priority,
		AssigneeID: t.AssigneeID.String, ParentID: t.ParentID.String, MilestoneID: t.MilestoneID.String,
		Tier: t.Tier, Model: t.Model,
	}
	tf, err := checkTicket(ctx, q, p, t.ID, in)
	if _, ok := errors.AsType[*Invalid](err); ok {
		err = nil // a stored ticket that no longer validates still diffs
	}
	if err != nil {
		return tf, err
	}
	if tf.tags, err = q.ListTicketTags(ctx, t.ID); err != nil {
		return tf, fmt.Errorf("ticket tags: %w", err)
	}
	sortTags(tf.tags)
	return tf, nil
}

// diffTicket lists the fields that differ, as event payload changes.
func diffTicket(old, cur ticketFields) map[string]Change {
	ch := map[string]Change{}
	if old.Title != cur.Title {
		ch["title"] = Change{old.Title, cur.Title}
	}
	if old.Body != cur.Body {
		ch["body"] = Change{}
	}
	if old.StatusID != cur.StatusID {
		ch["status"] = Change{old.status.Name, cur.status.Name}
	}
	if old.Priority != cur.Priority {
		ch["priority"] = Change{old.Priority, cur.Priority}
	}
	if old.AssigneeID != cur.AssigneeID {
		ch["assignee"] = Change{old.assignee, cur.assignee}
	}
	if old.ParentID != cur.ParentID {
		ch["parent"] = Change{old.parentKey, cur.parentKey}
	}
	if old.MilestoneID != cur.MilestoneID {
		ch["milestone"] = Change{old.milestone, cur.milestone}
	}
	if old.Tier != cur.Tier {
		ch["tier"] = Change{old.Tier, cur.Tier}
	}
	if old.Model != cur.Model {
		ch["model"] = Change{old.Model, cur.Model}
	}
	if from, to := tagNames(old.tags), tagNames(cur.tags); !slices.Equal(from, to) {
		ch["tags"] = Change{from, to}
	}
	return ch
}

// replaceTags makes the ticket's tag set exactly cur.
func (c *Core) replaceTags(ctx context.Context, q *gen.Queries, ticketID string, old, cur []gen.Tag) error {
	has := func(set []gen.Tag, id string) bool {
		return slices.ContainsFunc(set, func(t gen.Tag) bool { return t.ID == id })
	}
	for _, t := range old {
		if !has(cur, t.ID) {
			if err := q.RemoveTicketTag(ctx, gen.RemoveTicketTagParams{TicketID: ticketID, TagID: t.ID}); err != nil {
				return fmt.Errorf("untag ticket: %w", err)
			}
		}
	}
	for _, t := range cur {
		if !has(old, t.ID) {
			if err := q.AddTicketTag(ctx, gen.AddTicketTagParams{TicketID: ticketID, TagID: t.ID}); err != nil {
				return fmt.Errorf("tag ticket: %w", err)
			}
		}
	}
	return nil
}

// ResolveTicket finds a ticket by key through q (normally the reader). A
// key the ticket had before it moved to another project leads to it too:
// the answer is the ticket and the project it is in now, so callers name
// it by its current key (TicketKey{p.Key, t.Number}).
func (c *Core) ResolveTicket(ctx context.Context, q *gen.Queries, key TicketKey) (gen.Ticket, gen.Project, error) {
	p, err := q.GetProjectByKey(ctx, key.Project)
	if err != nil {
		return gen.Ticket{}, gen.Project{}, notFound(err, "get project")
	}
	t, err := q.GetTicketByNumber(ctx, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: key.Number})
	if errors.Is(err, sql.ErrNoRows) {
		t, p, err = resolveOldKey(ctx, q, p, key.Number)
	}
	if err != nil {
		return gen.Ticket{}, p, notFound(err, "get ticket")
	}
	return t, p, nil
}
