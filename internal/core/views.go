package core

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// Saved views (VAQ-178, ruling AB-R8): a list's canonical query kept under
// a name. Only the view's own actor reads, changes or deletes it; anyone
// else's is ErrNotFound. The query is the handler's canonical form
// (board.Filter.Query); core, which can't import board, checks only its
// length and that it parses. A view names no project or ticket, and its
// events carry neither.

// MaxViewName is the longest view name, in characters.
const MaxViewName = 80

// MaxViewQuery is the longest stored query, in bytes.
const MaxViewQuery = 2000

// ViewInput is a new view's name and query.
type ViewInput struct{ Name, Query string }

// ViewPatch names the fields of a view to change; nil leaves one as it is.
type ViewPatch struct{ Name, Query *string }

// ViewPayload is a view event's payload: view.created and view.deleted
// carry the id and name, view.updated also its changes (the name after).
type ViewPayload struct {
	ViewID  string       `json:"view_id"`
	Name    string       `json:"name"`
	Changes *ViewChanges `json:"changes,omitempty"`
}

// ViewChanges is what a view.updated changed: the name as [old, new], and
// query true when the query changed (the query itself stays in views).
type ViewChanges struct {
	Name  []string `json:"name,omitempty"`
	Query bool     `json:"query,omitempty"`
}

const viewLineMsg = "A view's name can't hold control characters or line breaks."

// viewName checks a view's name: trimmed, NFC, 1 to MaxViewName
// characters, one line, unique among the actor's other views by SameTag.
func viewName(ctx context.Context, q *gen.Queries, actorID, exceptID, name string) (string, error) {
	name = norm.NFC.String(strings.TrimSpace(name))
	switch {
	case name == "":
		return name, invalid("name", "Name the view.")
	case hasControl(name) || hasNewline(name):
		return name, invalid("name", viewLineMsg)
	case utf8.RuneCountInString(name) > MaxViewName:
		return name, invalid("name", "A view's name is at most 80 characters.")
	}
	vs, err := q.ListViewNames(ctx, actorID)
	if err != nil {
		return name, fmt.Errorf("list views: %w", err)
	}
	for _, v := range vs {
		if v.ID != exceptID && SameTag(v.Name, name) {
			return name, invalid("name", "You have a view called "+v.Name+".")
		}
	}
	return name, nil
}

// viewQuery checks a stored query: at most MaxViewQuery bytes, and one
// url.ParseQuery reads without error.
func viewQuery(s string) error {
	if len(s) > MaxViewQuery {
		return invalid("query", "This view's filters are too long to save.")
	}
	if _, err := url.ParseQuery(s); err != nil {
		return invalid("query", "This view's filters can't be read.")
	}
	return nil
}

// CreateView saves a view for actor by.
func (c *Core) CreateView(ctx context.Context, by string, in ViewInput) (gen.View, error) {
	var v gen.View
	if err := viewQuery(in.Query); err != nil {
		return v, err
	}
	err := c.tx(ctx, func(q *gen.Queries) error {
		name, err := viewName(ctx, q, by, "", in.Name)
		if err != nil {
			return err
		}
		now := timefmt.Format(c.Now())
		v, err = q.CreateView(ctx, gen.CreateViewParams{
			ID: idgen.New(), ActorID: by, Name: name, Query: in.Query, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("create view: %w", err)
		}
		return c.emit(ctx, q, by, EvViewCreated, "", "", ViewPayload{ViewID: v.ID, Name: v.Name})
	})
	return v, err
}

// UpdateView renames a view or changes its query; only the named fields
// change, and a patch that changes nothing writes nothing.
func (c *Core) UpdateView(ctx context.Context, by, id string, p ViewPatch) (gen.View, error) {
	var v gen.View
	if p.Query != nil {
		if err := viewQuery(*p.Query); err != nil {
			return v, err
		}
	}
	err := c.tx(ctx, func(q *gen.Queries) error {
		var err error
		if v, err = q.GetView(ctx, gen.GetViewParams{ID: id, ActorID: by}); err != nil {
			return notFound(err, "get view")
		}
		ch := ViewChanges{}
		name, query := v.Name, v.Query
		if p.Name != nil {
			if name, err = viewName(ctx, q, by, v.ID, *p.Name); err != nil {
				return err
			}
			if name != v.Name {
				ch.Name = []string{v.Name, name}
			}
		}
		if p.Query != nil && *p.Query != v.Query {
			query, ch.Query = *p.Query, true
		}
		if ch.Name == nil && !ch.Query {
			return nil
		}
		now := timefmt.Format(c.Now())
		if err := q.UpdateView(ctx, gen.UpdateViewParams{Name: name, Query: query, UpdatedAt: now, ID: v.ID}); err != nil {
			return fmt.Errorf("update view: %w", err)
		}
		v.Name, v.Query, v.UpdatedAt = name, query, now
		return c.emit(ctx, q, by, EvViewUpdated, "", "", ViewPayload{ViewID: v.ID, Name: name, Changes: &ch})
	})
	return v, err
}

// DeleteView removes a view.
func (c *Core) DeleteView(ctx context.Context, by, id string) error {
	return c.tx(ctx, func(q *gen.Queries) error {
		v, err := q.GetView(ctx, gen.GetViewParams{ID: id, ActorID: by})
		if err != nil {
			return notFound(err, "get view")
		}
		if err := q.DeleteView(ctx, v.ID); err != nil {
			return fmt.Errorf("delete view: %w", err)
		}
		return c.emit(ctx, q, by, EvViewDeleted, "", "", ViewPayload{ViewID: v.ID, Name: v.Name})
	})
}
