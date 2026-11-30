package handlers_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

type suggestAnswer struct {
	Tickets []struct {
		Key   string `json:"key"`
		Title string `json:"title"`
	} `json:"tickets"`
}

func suggestKeys(t *testing.T, e *webtest.Env, q, project string) []string {
	t.Helper()
	u := "/suggest/tickets?q=" + url.QueryEscape(q)
	if project != "" {
		u += "&project=" + url.QueryEscape(project)
	}
	r := e.Client().Get(u)
	if r.Status != 200 {
		t.Fatalf("%q: %d %s", q, r.Status, r.Body)
	}
	if cc := r.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("%q: Cache-Control %q", q, cc)
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("%q: Content-Type %q", q, ct)
	}
	var a suggestAnswer
	if err := json.Unmarshal([]byte(r.Body), &a); err != nil {
		t.Fatalf("%q: %v: %s", q, err, r.Body)
	}
	var shape map[string][]map[string]string
	if err := json.Unmarshal([]byte(r.Body), &shape); err != nil || len(shape) != 1 || shape["tickets"] == nil {
		t.Errorf("%q: shape %s", q, r.Body)
	}
	var keys []string
	for _, tk := range a.Tickets {
		keys = append(keys, tk.Key)
	}
	return keys
}

// TestSuggestTickets (AD-R9, AD-R10): the editor's ticket suggestions.
func TestSuggestTickets(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	mk := func(pid string, titles ...string) {
		for _, title := range titles {
			if _, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, pid, core.TicketInput{Title: title}); err != nil {
				t.Fatal(err)
			}
		}
	}
	mk(p.ID, "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine", "Ten", "Eleven", "Twelve", "Paste images in place", "<b>Bold</b> & \"quoted\"")
	o, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	mk(o.ID, "Other one", "Other two")
	a, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "ARC", Name: "Archive"})
	if err != nil {
		t.Fatal(err)
	}
	mk(a.ID, "Old thing")
	if err := e.Deps.Core.SetProjectArchived(bg, e.Deps.Actor.ID, a.ID, true); err != nil {
		t.Fatal(err)
	}
	big, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "BIG", Name: "Big"})
	if err != nil {
		t.Fatal(err)
	}
	var twenty []string
	for range 20 {
		twenty = append(twenty, "Same title")
	}
	mk(big.ID, twenty...)

	for _, tc := range []struct {
		name, q, project string
		want             []string
	}{
		{"the newest first", "VAQ-", "VAQ", []string{"VAQ-14", "VAQ-13", "VAQ-12", "VAQ-11", "VAQ-10", "VAQ-9", "VAQ-8", "VAQ-7"}},
		{"a number prefix", "VAQ-1", "VAQ", []string{"VAQ-1", "VAQ-14", "VAQ-13", "VAQ-12", "VAQ-11", "VAQ-10"}},
		{"leading zeros", "VAQ-007", "VAQ", []string{"VAQ-7"}},
		{"title words", "VAQ-paste im", "VAQ", []string{"VAQ-13"}},
		{"another project from this one", "OTH-2", "VAQ", []string{"OTH-2"}},
		{"unknown key", "UTF-8", "VAQ", nil},
		{"lower case", "vaq-1", "VAQ", nil},
		{"an archived project", "ARC-1", "VAQ", []string{"ARC-1"}},
		{"no project named", "VAQ-1", "", []string{"VAQ-1", "VAQ-14", "VAQ-13", "VAQ-12", "VAQ-11", "VAQ-10"}},
		{"an unknown project named", "VAQ-1", "NOPE", []string{"VAQ-1", "VAQ-14", "VAQ-13", "VAQ-12", "VAQ-11", "VAQ-10"}},
		{"no key at all", "paste", "VAQ", nil},
		{"empty", "", "VAQ", nil},
		{"zero", "VAQ-0", "VAQ", nil},
		{"no match", "VAQ-zzzz", "VAQ", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := suggestKeys(t, e, tc.q, tc.project); strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Errorf("%q: %v, want %v", tc.q, got, tc.want)
			}
		})
	}

	t.Run("an old key suggests the ticket under its key now", func(t *testing.T) {
		// OTH-1 moves to VAQ: it is VAQ-15 now and OTH-1 once was.
		tk, err := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: o.ID, Number: 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Deps.Core.MoveTicketToProject(bg, e.Deps.Actor.ID, tk.ID, p.ID, 0); err != nil {
			t.Fatal(err)
		}
		if got := suggestKeys(t, e, "OTH-1", "VAQ"); strings.Join(got, " ") != "VAQ-15" {
			t.Errorf("OTH-1: %v", got)
		}
		if got := suggestKeys(t, e, "OTH-", "VAQ"); strings.Join(got, " ") != "OTH-2" {
			t.Errorf("OTH-: %v", got)
		}
	})
	t.Run("twenty matches keep eight", func(t *testing.T) {
		if got := suggestKeys(t, e, "BIG-", "BIG"); len(got) != 8 {
			t.Errorf("%d suggestions: %v", len(got), got)
		}
		if got := suggestKeys(t, e, "BIG-same", "VAQ"); len(got) != 8 {
			t.Errorf("%d suggestions: %v", len(got), got)
		}
	})
	t.Run("a long query is clipped, not refused", func(t *testing.T) {
		if got := suggestKeys(t, e, "VAQ-"+strings.Repeat("x", 500), "VAQ"); len(got) != 0 {
			t.Errorf("%v", got)
		}
	})
	t.Run("titles are data, sent as JSON", func(t *testing.T) {
		r := e.Client().Get("/suggest/tickets?project=VAQ&q=" + url.QueryEscape("VAQ-bold"))
		var a suggestAnswer
		if err := json.Unmarshal([]byte(r.Body), &a); err != nil || len(a.Tickets) != 1 {
			t.Fatalf("%v %s", err, r.Body)
		}
		if a.Tickets[0].Title != `<b>Bold</b> & "quoted"` || a.Tickets[0].Key != "VAQ-14" {
			t.Errorf("%+v", a.Tickets[0])
		}
	})
	t.Run("a post is refused", func(t *testing.T) {
		if r := e.Client().Post("/suggest/tickets", url.Values{}); r.Status != 405 {
			t.Errorf("%d", r.Status)
		}
	})
}
