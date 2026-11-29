package handlers

import (
	"context"
	"encoding/json"
	"html/template"
	"strings"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/markdown"
	"github.com/stazelabs/vaquero/internal/units"
)

// What a page resolves at most (AA-R11); the rest of the names stay plain.
const (
	maxLinkTickets   = 500
	maxLinkDecisions = 200
	linkTitleMax     = 80
)

// pageLinks resolves every name the docs and texts hold (ticket keys,
// project keys, decision ids) in a fixed number of reads: at most one
// ListProjects, one ListTicketsByKeys and one ListDecisionIDs, whatever
// the number of names, and none for a page naming nothing. A key that
// isn't a ticket now but was one before it moved links to the key now
// (the text stays as typed); a name that resolves to nothing is left
// out, so it stays plain. git says the page takes git names (AA-R4);
// nothing here runs git.
func pageLinks(ctx context.Context, d Deps, git bool, docs []*markdown.Doc, texts []string) (markdown.Links, error) {
	l := markdown.Links{Git: git}
	var f markdown.Found
	seen := map[string]bool{}
	add := func(dst *[]string, kind string, names []string) {
		for _, n := range names {
			if k := kind + n; !seen[k] {
				seen[k] = true
				*dst = append(*dst, n)
			}
		}
	}
	for _, doc := range docs {
		g := doc.Found()
		add(&f.Tickets, "t", g.Tickets)
		add(&f.Projects, "p", g.Projects)
		add(&f.Decisions, "d", g.Decisions)
	}
	for _, s := range texts {
		g := markdown.FindText(s)
		add(&f.Tickets, "t", g.Tickets)
		add(&f.Projects, "p", g.Projects)
		add(&f.Decisions, "d", g.Decisions)
	}
	if len(f.Tickets)+len(f.Projects)+len(f.Decisions) == 0 {
		return l, nil
	}
	if len(f.Tickets)+len(f.Projects) > 0 {
		projects, err := d.R.ListProjects(ctx)
		if err != nil {
			return l, err
		}
		have := make(map[string]string, len(projects))
		for _, p := range projects {
			have[p.Key] = p.Name
		}
		l.Projects = map[string]markdown.Target{}
		for _, k := range f.Projects {
			if name, ok := have[k]; ok {
				l.Projects[k] = markdown.Target{Href: "/p/" + k, Title: tidyTitle(k + " · " + name)}
			}
		}
		var keys []string
		for _, k := range f.Tickets {
			if i := strings.LastIndexByte(k, '-'); i > 0 && have[k[:i]] != "" && len(keys) < maxLinkTickets {
				keys = append(keys, k)
			}
		}
		if len(keys) > 0 {
			raw, err := json.Marshal(keys)
			if err != nil {
				return l, err
			}
			rows, err := d.R.ListTicketsByKeys(ctx, string(raw))
			if err != nil {
				return l, err
			}
			l.Tickets = make(map[string]markdown.Target, len(rows))
			current := map[string]bool{}
			for _, r := range rows {
				if r.ViaOld == 0 {
					current[r.Typed] = true
				}
			}
			for _, r := range rows {
				if r.ViaOld == 1 && current[r.Typed] {
					continue // a key a ticket has now wins over one it had
				}
				now := core.TicketKey{Project: r.ProjectKey, Number: r.Number}.String()
				l.Tickets[r.Typed] = markdown.Target{Href: "/t/" + now, Title: tidyTitle(now + " · " + r.Title)}
			}
		}
	}
	if ids := f.Decisions; len(ids) > 0 {
		ids = ids[:min(len(ids), maxLinkDecisions)]
		raw, err := json.Marshal(ids)
		if err != nil {
			return l, err
		}
		rows, err := d.R.ListDecisionIDs(ctx, string(raw))
		if err != nil {
			return l, err
		}
		l.Decisions = make(map[string]markdown.Target, len(rows))
		for _, r := range rows {
			l.Decisions[r.ID] = markdown.Target{Href: "/decisions/" + r.ID, Title: tidyTitle("Decision · " + r.Question)}
		}
	}
	return l, nil
}

// tidyTitle is a link's title on one line, cut short.
func tidyTitle(s string) string {
	return units.Clip(strings.Join(strings.Fields(s), " "), linkTitleMax)
}

// linkSet collects a page's Markdown texts and sentences, resolves their
// names once and renders each text with the links (VAQ-226, AA-R5): a
// builder registers each text with md (its dst is filled by finish) and
// each sentence with text, then finish runs the one batch.
type linkSet struct {
	d     Deps
	git   bool
	docs  []*markdown.Doc
	dsts  []*template.HTML
	texts []string
}

func newLinkSet(d Deps, git bool) *linkSet { return &linkSet{d: d, git: git} }

// md renders src into *dst when finish runs. dst must stay valid until
// then: register after the slice holding it has stopped growing.
func (l *linkSet) md(src string, dst *template.HTML) {
	if strings.TrimSpace(src) == "" {
		*dst = ""
		return
	}
	l.docs = append(l.docs, markdown.Parse(src))
	l.dsts = append(l.dsts, dst)
}

// text registers a plain sentence whose names the page resolves too.
func (l *linkSet) text(s string) { l.texts = append(l.texts, s) }

// finish resolves everything registered and fills each dst. The links are
// returned for sentences drawn with them.
func (l *linkSet) finish(ctx context.Context) (markdown.Links, error) {
	links, err := pageLinks(ctx, l.d, l.git, l.docs, l.texts)
	if err != nil {
		return links, err
	}
	for i, doc := range l.docs {
		*l.dsts[i] = doc.HTML(links)
	}
	return links, nil
}

// renderMarkdown is one text rendered with its own batch, for a fragment
// that has no page to share one with.
func renderMarkdown(ctx context.Context, d Deps, src string) (template.HTML, error) {
	var out template.HTML
	l := newLinkSet(d, false)
	l.md(src, &out)
	_, err := l.finish(ctx)
	return out, err
}
