package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/criteria"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// Acceptance criteria (VAQ-331). A ticket's criteria are the list items
// under its "Acceptance criteria" heading (internal/criteria). Every save
// that changes a description marks them with "AC-{n}: " in the same
// transaction, before anything hashes the text, so the stored text, the
// requirement hash and the criteria rows always agree; a save that leaves
// the description alone never marks. Numbers come from tickets.next_ac and
// are never reused. A criterion's state (open, met, waived; removed when
// its item leaves the text) changes only through SetCriterion, which never
// raises the ticket's version or updated_at.

// Criterion states.
const (
	CriterionOpen    = "open"
	CriterionMet     = "met"
	CriterionWaived  = "waived"
	CriterionRemoved = "removed"
)

// Evidence kinds.
const (
	EvidenceTest   = "test"
	EvidenceCommit = "commit"
	EvidenceReview = "review"
	EvidenceNote   = "note"
)

// LegacyCheckedNote is the evidence a "- [x]" item gets when its ticket's
// criteria are first taken up: it was checked in the text before criteria
// were tracked. Once a ticket tracks criteria, a checkbox is only text.
const LegacyCheckedNote = "Checked in the text before criteria were tracked."

// The criteria refusals, word for word.
const (
	msgNeedEvidence = "Add evidence: a test, a commit, a review or a note."
	msgOwnerWaives  = "Only the owner waives a criterion."
	msgWhoReopens   = "Only the owner or the agent that marked it reopens a criterion."
)

// maxEvidence bounds the evidence one change adds; maxEvidenceText a
// target's characters (the column allows 2,000).
const (
	maxEvidence     = 20
	maxEvidenceText = 2000
)

// Evidence is one piece of evidence for a criterion: a test as
// "path:Name", a commit (7 to 40 hex characters), a review (a decision id
// in the ticket's project) or a note.
type Evidence struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// CriterionPayload is a criterion.updated event's payload: the criterion,
// its new state, the evidence this change added and the note given.
type CriterionPayload struct {
	Number   int64      `json:"number"`
	State    string     `json:"state"`
	Evidence []Evidence `json:"evidence"`
	Note     string     `json:"note,omitempty"`
}

// criteriaChange is what a description save did to the criteria, carried in
// its ticket.updated payload as "criteria" when any list is non-empty.
type criteriaChange struct {
	Added   []int64 `json:"added"`
	Removed []int64 `json:"removed"`
	Reset   []int64 `json:"reset"`
}

func (cc criteriaChange) empty() bool {
	return len(cc.Added)+len(cc.Removed)+len(cc.Reset) == 0
}

// payload is cc with every list present, [] for none.
func (cc criteriaChange) payload() criteriaChange {
	for _, l := range []*[]int64{&cc.Added, &cc.Removed, &cc.Reset} {
		if *l == nil {
			*l = []int64{}
		}
	}
	return cc
}

// markCriteria marks body's criteria for ticket t inside a save that changes
// t's description, and keeps the criteria rows in step: new items get rows,
// items gone from the text are removed, and a kept one whose text changed has
// it stored and, when it was met or waived, goes back to open (reset): its
// evidence or waiver was for the old text. New rows are open, except on the
// first take-up when legacy is set and t has no rows at all: there a "- [x]"
// item is met, with LegacyCheckedNote as by's note. Saves and ImportTicket
// set legacy; CreateTicket doesn't, so a new ticket's ticked boxes start
// open. creating is set by both CreateTicket and ImportTicket: the body is
// new, so its rows are written even when marking leaves the body as it was;
// otherwise a save whose marked body equals the stored one writes nothing. It sets t's
// next_ac and returns the marked body. A body the parser can't read is
// stored as given, its criteria left alone. The caller has checked the
// version and the unmarked body.
func (c *Core) markCriteria(ctx context.Context, q *gen.Queries, by string, t gen.Ticket, body string, legacy, creating bool) (string, criteriaChange, error) {
	var cc criteriaChange
	rows, err := q.ListCriteria(ctx, t.ID)
	if err != nil {
		return "", cc, fmt.Errorf("list criteria: %w", err)
	}
	firstTakeUp := legacy && len(rows) == 0
	stored := map[int64]gen.Criterion{}
	var prior []criteria.Prior
	for _, r := range rows {
		if r.State == CriterionRemoved {
			continue
		}
		stored[r.Number] = r
		prior = append(prior, criteria.Prior{Number: r.Number, Text: r.Text})
	}
	res := criteria.Mark(body, prior, t.NextAc)
	if res.Unparsed {
		return body, cc, nil
	}
	if !creating && res.Body == t.Body {
		// No change to the stored text, so no event: write nothing; the
		// take-up happens on the next real change.
		return res.Body, cc, nil
	}
	if len([]rune(res.Body)) > 100000 {
		return "", cc, invalid("body", "Keep the description under 100,000 characters.")
	}
	now := timefmt.Format(c.Now())
	added := map[int64]bool{}
	for _, n := range res.Added {
		added[n] = true
	}
	for _, it := range res.Items {
		if added[it.Number] {
			state, marked := CriterionOpen, sql.NullString{}
			if firstTakeUp && it.Checked != nil && *it.Checked {
				state, marked = CriterionMet, nullString(by)
			}
			if err := q.InsertCriterion(ctx, gen.InsertCriterionParams{
				TicketID: t.ID, Number: it.Number, Text: it.Text, Form: it.Form, State: state,
				MarkedBy: marked, UpdatedBy: by, UpdatedAt: now,
			}); err != nil {
				return "", cc, fmt.Errorf("insert criterion: %w", err)
			}
			if state == CriterionMet {
				if err := c.addEvidence(ctx, q, by, t.ID, it.Number, Evidence{Kind: EvidenceNote, Target: LegacyCheckedNote}, now); err != nil {
					return "", cc, err
				}
			}
			continue
		}
		r, ok := stored[it.Number]
		if !ok || r.Text == it.Text && r.Form == it.Form {
			continue
		}
		state, marked := r.State, r.MarkedBy
		if criteria.Normalize(r.Text) != criteria.Normalize(it.Text) && (r.State == CriterionMet || r.State == CriterionWaived) {
			state, marked = CriterionOpen, sql.NullString{}
			cc.Reset = append(cc.Reset, it.Number)
		}
		if err := q.UpdateCriterionText(ctx, gen.UpdateCriterionTextParams{
			Text: it.Text, Form: it.Form, State: state, MarkedBy: marked, UpdatedBy: by, UpdatedAt: now,
			TicketID: t.ID, Number: it.Number,
		}); err != nil {
			return "", cc, fmt.Errorf("update criterion: %w", err)
		}
	}
	for _, n := range res.Removed {
		if err := q.RemoveCriterion(ctx, gen.RemoveCriterionParams{UpdatedBy: by, UpdatedAt: now, TicketID: t.ID, Number: n}); err != nil {
			return "", cc, fmt.Errorf("remove criterion: %w", err)
		}
	}
	if res.Next != t.NextAc {
		if err := q.SetTicketNextAC(ctx, gen.SetTicketNextACParams{NextAc: res.Next, ID: t.ID}); err != nil {
			return "", cc, fmt.Errorf("next criterion number: %w", err)
		}
	}
	cc.Added, cc.Removed = res.Added, res.Removed
	return res.Body, cc, nil
}

func (c *Core) addEvidence(ctx context.Context, q *gen.Queries, by, ticketID string, number int64, e Evidence, at string) error {
	if err := q.AddCriterionEvidence(ctx, gen.AddCriterionEvidenceParams{
		ID: idgen.New(), TicketID: ticketID, Number: number, Kind: e.Kind, Target: e.Target, AddedBy: by, AddedAt: at,
	}); err != nil {
		return fmt.Errorf("add evidence: %w", err)
	}
	return nil
}

var (
	commitRE = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
	spaceRE  = regexp.MustCompile(`\s`)
)

// checkEvidence validates and normalises each piece of evidence for a
// criterion of ticket t (a review must be a decision in t's project).
func checkEvidence(ctx context.Context, q *gen.Queries, t gen.Ticket, in []Evidence) ([]Evidence, error) {
	if len(in) > maxEvidence {
		return nil, invalid("evidence", fmt.Sprintf("Give at most %d pieces of evidence at once.", maxEvidence))
	}
	out := make([]Evidence, 0, len(in))
	for _, e := range in {
		kind := strings.ToLower(strings.TrimSpace(e.Kind))
		target := strings.TrimSpace(norm.NFC.String(e.Target))
		switch {
		case hasControl(target):
			return nil, invalid("evidence", controlMsg)
		case len([]rune(target)) > maxEvidenceText:
			return nil, invalid("evidence", "Keep each piece of evidence under 2,000 characters.")
		}
		switch kind {
		case EvidenceTest:
			i := strings.LastIndex(target, ":")
			if i <= 0 || i == len(target)-1 || spaceRE.MatchString(target) {
				return nil, invalid("evidence", "Name a test as path:Name, like internal/core/criteria_test.go:TestSetCriterionRules.")
			}
		case EvidenceCommit:
			if !commitRE.MatchString(target) {
				return nil, invalid("evidence", "Give a commit as 7 to 40 hex characters.")
			}
			target = strings.ToLower(target)
		case EvidenceReview:
			target = strings.ToUpper(target)
			d, err := q.GetDecision(ctx, target)
			switch {
			case errors.Is(err, sql.ErrNoRows) || err == nil && d.ProjectID != t.ProjectID:
				return nil, invalid("evidence", "Give a review as the id of a decision in this ticket's project.")
			case err != nil:
				return nil, fmt.Errorf("get decision: %w", err)
			}
		case EvidenceNote:
			if target == "" {
				return nil, invalid("evidence", "Write the note.")
			}
		default:
			return nil, invalid("evidence", "Choose evidence of kind test, commit, review or note.")
		}
		out = append(out, Evidence{Kind: kind, Target: target})
	}
	return out, nil
}

// SetCriterion changes the state of criterion number of a ticket and adds
// evidence, with one criterion.updated event; the ticket's version and
// updated_at stay. met needs at least one piece of evidence (a note counts)
// and records by as who marked it (kept when it was met already); open is for the owner or
// the actor that marked it and takes no evidence ("Evidence is for met.");
// waived is for the owner acting directly (ownerDirect), with a note. The
// state and who asks are checked before the evidence. A note on
// met or waived is stored as note evidence too; a reopening's note is only
// in the event. A removed or unknown criterion is ErrNotFound. Reopening an
// open criterion with nothing given, or asking for the state one has with
// no evidence or note, changes nothing.
func (c *Core) SetCriterion(ctx context.Context, by, ticketID string, number int64, state string, evidence []Evidence, note string) (gen.Criterion, error) {
	var row gen.Criterion
	err := c.tx(ctx, func(q *gen.Queries) error {
		t, err := q.GetTicket(ctx, ticketID)
		if err != nil {
			return notFound(err, "get ticket")
		}
		if row, err = q.GetCriterion(ctx, gen.GetCriterionParams{TicketID: t.ID, Number: number}); err != nil {
			return notFound(err, "get criterion")
		}
		if row.State == CriterionRemoved {
			return ErrNotFound
		}
		note = strings.TrimSpace(norm.NFC.String(note))
		switch {
		case hasControl(note):
			return invalid("note", controlMsg)
		case len([]rune(note)) > maxEvidenceText:
			return invalid("note", "Keep the note under 2,000 characters.")
		}
		// Who may ask, then what was given (an agent waiving hears the
		// owner rule first).
		marked := row.MarkedBy
		switch state {
		case CriterionMet:
			// A note is evidence too (stored as note evidence below).
			if len(evidence) == 0 && note == "" && row.State != CriterionMet {
				return invalid("evidence", msgNeedEvidence)
			}
			if row.State != CriterionMet {
				marked = nullString(by)
			}
		case CriterionOpen:
			if row.State == CriterionOpen {
				if len(evidence) == 0 && note == "" {
					return nil
				}
				if note != "" {
					return invalid("note", "This criterion is open already.")
				}
			} else {
				owner, err := byOwner(ctx, q, by)
				if err != nil {
					return err
				}
				if !owner && marked.String != by {
					return invalid("state", msgWhoReopens)
				}
			}
			if len(evidence) > 0 {
				return invalid("evidence", "Evidence is for met.")
			}
			marked = sql.NullString{}
		case CriterionWaived:
			if _, err := ownerDirect(ctx, q, by, "state", msgOwnerWaives); err != nil {
				return err
			}
			if note == "" {
				return invalid("note", "Say why in a note.")
			}
			if row.State != CriterionWaived {
				marked = nullString(by)
			}
		default:
			return invalid("state", "Choose open, met or waived.")
		}
		ev, err := checkEvidence(ctx, q, t, evidence)
		if err != nil {
			return err
		}
		if state == row.State && len(ev) == 0 && note == "" {
			return nil
		}
		now := timefmt.Format(c.Now())
		// Evidence is what a criterion was marked met or waived with: a
		// note is stored with it then; a reopening's note is the event's.
		stored := ev
		if note != "" && state != CriterionOpen {
			stored = append(slices.Clone(ev), Evidence{Kind: EvidenceNote, Target: note})
		}
		for _, e := range stored {
			if err := c.addEvidence(ctx, q, by, t.ID, number, e, now); err != nil {
				return err
			}
		}
		if row, err = q.SetCriterionState(ctx, gen.SetCriterionStateParams{
			State: state, MarkedBy: marked, UpdatedBy: by, UpdatedAt: now, TicketID: t.ID, Number: number,
		}); err != nil {
			return fmt.Errorf("set criterion: %w", err)
		}
		return c.emit(ctx, q, by, EvCriterionUpdated, t.ProjectID, t.ID, CriterionPayload{Number: number, State: state, Evidence: ev, Note: note})
	})
	return row, err
}
