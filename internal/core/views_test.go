package core_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

func init() {
	ops = append(ops,
		coreOp{"CreateView",
			func(c *core.Core, f fixture) error {
				_, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: "Bugs", Query: "tag=bug"})
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: " ", Query: "tag=bug"})
				return err
			}},
		coreOp{"UpdateView",
			func(c *core.Core, f fixture) error {
				_, err := c.UpdateView(bg, f.Owner.ID, f.View.ID, core.ViewPatch{Name: new("Renamed")})
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.UpdateView(bg, f.Owner.ID, f.View.ID, core.ViewPatch{Query: new("%zz")})
				return err
			}},
		coreOp{"DeleteView",
			func(c *core.Core, f fixture) error { return c.DeleteView(bg, f.Owner.ID, f.View.ID) },
			func(c *core.Core, f fixture) error { return c.DeleteView(bg, f.Owner.ID, "no-such-view") }},
	)
	for _, name := range []string{"UpdateView", "DeleteView"} {
		opSetup[name] = func(t *testing.T, c *core.Core, f *fixture) {
			v, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: "Bugs", Query: "tag=bug"})
			if err != nil {
				t.Fatal(err)
			}
			f.View = v
		}
	}
}

func TestViews(t *testing.T) {
	c, d, f := newFixture(t)
	count := func() int64 { return eventCount(t, d) }

	before := count()
	v, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: " Audit ", Query: "by=priority&project=" + f.Project.ID})
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "Audit" || v.ActorID != f.Owner.ID || v.Query != "by=priority&project="+f.Project.ID {
		t.Fatalf("%+v", v)
	}
	kind, p := lastEvent(t, d)
	if count() != before+1 || kind != core.EvViewCreated || !reflect.DeepEqual(p, map[string]any{"view_id": v.ID, "name": "Audit"}) {
		t.Fatalf("%d %s %v", count()-before, kind, p)
	}

	// The name is unique among the actor's views, folded as tags are.
	_, err = c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: "audit"})
	wantField(t, err, "name", "You have a view called Audit.")

	// Rename.
	before = count()
	v, err = c.UpdateView(bg, f.Owner.ID, v.ID, core.ViewPatch{Name: new("Triage")})
	if err != nil || v.Name != "Triage" {
		t.Fatalf("%+v %v", v, err)
	}
	kind, p = lastEvent(t, d)
	if count() != before+1 || kind != core.EvViewUpdated || !reflect.DeepEqual(p, map[string]any{
		"view_id": v.ID, "name": "Triage", "changes": map[string]any{"name": []any{"Audit", "Triage"}},
	}) {
		t.Fatalf("%d %s %v", count()-before, kind, p)
	}
	// A case-only rename of itself is no clash.
	if _, err := c.UpdateView(bg, f.Owner.ID, v.ID, core.ViewPatch{Name: new("triage")}); err != nil {
		t.Fatal(err)
	}

	// Change the query.
	before = count()
	v, err = c.UpdateView(bg, f.Owner.ID, v.ID, core.ViewPatch{Query: new("tag=bug")})
	if err != nil || v.Query != "tag=bug" {
		t.Fatalf("%+v %v", v, err)
	}
	kind, p = lastEvent(t, d)
	if count() != before+1 || kind != core.EvViewUpdated || !reflect.DeepEqual(p, map[string]any{
		"view_id": v.ID, "name": "triage", "changes": map[string]any{"query": true},
	}) {
		t.Fatalf("%d %s %v", count()-before, kind, p)
	}

	// An unchanged update writes nothing.
	before = count()
	if _, err := c.UpdateView(bg, f.Owner.ID, v.ID, core.ViewPatch{Name: new("triage"), Query: new("tag=bug")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateView(bg, f.Owner.ID, v.ID, core.ViewPatch{}); err != nil {
		t.Fatal(err)
	}
	if count() != before {
		t.Fatal("an unchanged update wrote an event")
	}

	// Name refusals.
	for name, want := range map[string]string{
		"   ":                   "Name the view.",
		strings.Repeat("x", 81): "A view's name is at most 80 characters.",
		"two\nlines":            "A view's name can't hold control characters or line breaks.",
		"bell\a":                "A view's name can't hold control characters or line breaks.",
		"para graph":            "A view's name can't hold control characters or line breaks.",
	} {
		_, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: name})
		wantField(t, err, "name", want)
		_, err = c.UpdateView(bg, f.Owner.ID, v.ID, core.ViewPatch{Name: new(name)})
		wantField(t, err, "name", want)
	}
	if _, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: strings.Repeat("é", 80)}); err != nil {
		t.Fatalf("80 characters: %v", err)
	}

	// Query refusals.
	for _, q := range []string{strings.Repeat("a", 2001), "tag=%zz", "a=1;b=2"} {
		_, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: "Q", Query: q})
		if err == nil || !hasField(err, "query") {
			t.Errorf("query %.20q: %v", q, err)
		}
		_, err = c.UpdateView(bg, f.Owner.ID, v.ID, core.ViewPatch{Query: new(q)})
		if err == nil || !hasField(err, "query") {
			t.Errorf("update query %.20q: %v", q, err)
		}
	}
	if _, err := c.CreateView(bg, f.Owner.ID, core.ViewInput{Name: "Long", Query: "tag=" + strings.Repeat("a", 1996)}); err != nil {
		t.Fatalf("2,000 bytes: %v", err)
	}

	// Another actor's view is not found, and its name is free for them.
	other := agent(t, c, f.Owner, "builder")
	if _, err := c.UpdateView(bg, other.ID, v.ID, core.ViewPatch{Name: new("Mine")}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("update: %v", err)
	}
	if err := c.DeleteView(bg, other.ID, v.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("delete: %v", err)
	}
	if _, err := c.CreateView(bg, other.ID, core.ViewInput{Name: "Triage"}); err != nil {
		t.Fatalf("another actor's name clashed: %v", err)
	}

	// Delete.
	before = count()
	if err := c.DeleteView(bg, f.Owner.ID, v.ID); err != nil {
		t.Fatal(err)
	}
	kind, p = lastEvent(t, d)
	if count() != before+1 || kind != core.EvViewDeleted || !reflect.DeepEqual(p, map[string]any{"view_id": v.ID, "name": "triage"}) {
		t.Fatalf("%d %s %v", count()-before, kind, p)
	}
	if err := c.DeleteView(bg, f.Owner.ID, v.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func hasField(err error, field string) bool {
	var inv *core.Invalid
	return errors.As(err, &inv) && inv.Fields[field] != ""
}

func wantField(t *testing.T, err error, field, want string) {
	t.Helper()
	var inv *core.Invalid
	if !errors.As(err, &inv) || inv.Fields[field] != want {
		t.Errorf("want %s %q, got %v", field, want, err)
	}
}
