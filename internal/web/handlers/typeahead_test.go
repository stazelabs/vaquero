package handlers_test

import (
	"net/url"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// TestTypeAheadCurrentAfterRefusal (VAQ-255): a refused type-ahead save
// re-renders the box with what was typed, and data-current holds the value
// with nothing typed, so closing the menu can put it back.
func TestTypeAheadCurrentAfterRefusal(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	one := ticket(t, e, p, core.TicketInput{Title: "One"})
	ticket(t, e, p, core.TicketInput{Title: "Two", ParentID: one.ID})
	c := e.Client()
	r := fields(t, e, c, "VAQ-2", url.Values{"parent": {"VAQ-50"}})
	contains(t, r.Body, `value="VAQ-50"`, `data-current="VAQ-1"`)
	r = fields(t, e, c, "VAQ-2", url.Values{"add_tag": {"a\x01b"}})
	contains(t, r.Body, `data-current=""`)
	lacks(t, r.Body, `data-current="VAQ-50"`)
}
