package templates

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// ActivityView is the activity page (VAQ-176): the filter bar, the rows of
// one page, its notices and its links to the pages beside it.
type ActivityView struct {
	Bar     ActivityBar
	Events  []EventView
	Notices []ActivityNotice
	// Project is set on a project's own page, where the project is fixed.
	Project *gen.Project
	// Note says the ticket filter overrode the project.
	Note string
	// Live is true on the first page, newest first: #feed follows changes.
	// Other pages get #feed-new instead.
	Live bool
	// Self is the address #feed refreshes from (the filters, no bounds).
	Self string
	// Older and Newer link the pages toward older and newer events; "" is
	// none.
	Older, Newer string
	// Filtered is true when any filter or bound is in the address.
	Filtered bool
}

// ActivityNotice is a filter value that means nothing, with the address
// that drops that filter alone.
type ActivityNotice struct{ Text, Clear string }

// ActivityOption is a project or an agent a menu offers.
type ActivityOption struct{ Value, Label string }

// ActivityBar is the filter row: the address's filters and what the menus
// offer. Q holds project, who, kind (repeated), ticket, from, to and order.
type ActivityBar struct {
	Base     string // "/activity" or "/p/KEY/activity"
	Q        url.Values
	Fixed    bool // a project's page: no project menu
	Projects []ActivityOption
	Agents   []ActivityOption
	// TicketLabel is the ticket filter as a key, when it resolved.
	TicketLabel string
}

// href is Base with Q changed by mut, bounds dropped.
func (b ActivityBar) href(mut func(url.Values)) string {
	q := url.Values{}
	for k, v := range b.Q {
		q[k] = slices.Clone(v)
	}
	q.Del("before")
	q.Del("after")
	if mut != nil {
		mut(q)
	}
	for k, v := range q {
		if len(v) == 0 || (len(v) == 1 && v[0] == "") {
			delete(q, k)
		}
	}
	if len(q) == 0 {
		return b.Base
	}
	return b.Base + "?" + q.Encode()
}

func (b ActivityBar) with(key, value string) string {
	return b.href(func(q url.Values) { q.Set(key, value) })
}

func (b ActivityBar) without(key string) string { return b.Without(key) }

// Without is the address with the named filters off.
func (b ActivityBar) Without(keys ...string) string {
	return b.href(func(q url.Values) {
		for _, k := range keys {
			q.Del(k)
		}
	})
}

// ToggleKind is the address with a kind group switched.
func (b ActivityBar) ToggleKind(slug string) string { return b.toggleKind(slug) }

func (b ActivityBar) toggleKind(slug string) string {
	return b.href(func(q url.Values) {
		kinds := q["kind"]
		if i := slices.Index(kinds, slug); i >= 0 {
			q["kind"] = slices.Delete(slices.Clone(kinds), i, i+1)
		} else {
			q["kind"] = append(slices.Clone(kinds), slug)
		}
	})
}

// Page is the address of the page beside this one: key is "before" or
// "after", seq the bound.
func (b ActivityBar) Page(key string, seq int64) string {
	return b.href(func(q url.Values) { q.Set(key, itoa(seq)) })
}

// Plain is the address with the filters and no bound or order: the first
// page, newest first.
func (b ActivityBar) Plain() string { return b.without("order") }

// Clear is Base alone: every filter off.
func (b ActivityBar) Clear() string { return b.Base }

// NewBase is the address #feed-new reads.
func (b ActivityBar) NewBase() string {
	return strings.TrimSuffix(b.Base, "/activity") + "/activity/new"
}

// Active reports whether any filter is set.
func (b ActivityBar) Active() bool {
	for _, k := range []string{"project", "who", "kind", "ticket", "from", "to", "order"} {
		for _, v := range b.Q[k] {
			if v != "" {
				return true
			}
		}
	}
	return false
}

// activityChip is an active filter, with the address that removes it.
type activityChip struct{ Label, Href string }

func (b ActivityBar) chips() []activityChip {
	var out []activityChip
	if v := b.Q.Get("project"); v != "" && !b.Fixed {
		out = append(out, activityChip{strings.ToUpper(v), b.without("project")})
	}
	if v := b.Q.Get("who"); v != "" {
		out = append(out, activityChip{b.whoLabel(v), b.without("who")})
	}
	for _, slug := range b.Q["kind"] {
		if slug == "" {
			continue
		}
		label := slug
		if g, ok := core.KindGroupFor(slug); ok {
			label = g.Name
		}
		out = append(out, activityChip{label, b.toggleKind(slug)})
	}
	if v := b.Q.Get("ticket"); v != "" {
		label := b.TicketLabel
		if label == "" {
			label = v
		}
		out = append(out, activityChip{label, b.without("ticket")})
	}
	if v := b.Q.Get("from"); v != "" {
		out = append(out, activityChip{"From " + v, b.without("from")})
	}
	if v := b.Q.Get("to"); v != "" {
		out = append(out, activityChip{"To " + v, b.without("to")})
	}
	if b.Q.Get("order") == "oldest" {
		out = append(out, activityChip{"Oldest first", b.without("order")})
	}
	return out
}

func (b ActivityBar) whoLabel(v string) string {
	switch v {
	case "owner":
		return "People"
	case "agents":
		return "Agents"
	}
	return strings.TrimPrefix(v, "agent:")
}

func (b ActivityBar) projectItems() []MenuItem {
	cur := strings.ToUpper(b.Q.Get("project"))
	items := []MenuItem{{Label: "All projects", Href: b.without("project"), On: cur == ""}}
	for _, p := range b.Projects {
		items = append(items, MenuItem{Label: p.Label, Href: b.with("project", p.Value), On: cur == p.Value})
	}
	return items
}

func (b ActivityBar) whoItems() []MenuItem {
	cur := b.Q.Get("who")
	items := []MenuItem{
		{Label: "Everyone", Href: b.without("who"), On: cur == ""},
		{Label: "People", Href: b.with("who", "owner"), On: cur == "owner"},
		{Label: "Agents", Href: b.with("who", "agents"), On: cur == "agents"},
	}
	for _, a := range b.Agents {
		items = append(items, MenuItem{Label: a.Label, Href: b.with("who", a.Value), On: cur == a.Value})
	}
	return items
}

func (b ActivityBar) kindItems() []MenuItem {
	var items []MenuItem
	for _, g := range core.KindGroups() {
		items = append(items, MenuItem{Label: g.Name, Href: b.toggleKind(g.Slug), On: slices.Contains(b.Q["kind"], g.Slug)})
	}
	return items
}

func (b ActivityBar) orderItems() []MenuItem {
	old := b.Q.Get("order") == "oldest"
	return []MenuItem{
		{Label: "Newest first", Href: b.without("order"), On: !old},
		{Label: "Oldest first", Href: b.with("order", "oldest"), On: old},
	}
}

// hiddenFilters is the filters the ticket and date form carries beside its
// own boxes.
func (b ActivityBar) hiddenFilters() [][2]string {
	var out [][2]string
	for _, k := range []string{"project", "who", "kind", "order"} {
		if k == "project" && b.Fixed {
			continue
		}
		for _, v := range b.Q[k] {
			if v != "" {
				out = append(out, [2]string{k, v})
			}
		}
	}
	return out
}

// NewHref is #feed-new's address: the filters and the sequence it counts
// events after.
func (b ActivityBar) NewHref(since string) string {
	q := url.Values{}
	for _, k := range []string{"project", "who", "kind", "ticket", "from", "to"} {
		for _, v := range b.Q[k] {
			if v != "" {
				q.Add(k, v)
			}
		}
	}
	q.Set("since", since)
	return b.NewBase() + "?" + q.Encode()
}

// PageSince is the sequence the page was read at, as text.
func PageSince(ctx context.Context) string {
	s, _ := eventSeq(ctx)
	return s
}
