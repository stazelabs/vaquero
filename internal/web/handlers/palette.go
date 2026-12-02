package handlers

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/search"
	"github.com/stazelabs/vaquero/internal/units"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// paletteTickets is the most tickets the palette shows (AB-R3).
const paletteTickets = 6

// maxPaletteQuery is the most characters of the palette's query that count.
const maxPaletteQuery = 200

// Palette is GET /palette?q=&project=&ticket=&selected=&list=1, the command
// palette's rows (VAQ-177, AB-R3): with no text the actions that apply
// here, pages, projects and views; with text the best tickets first, then
// whatever matches, then Search for the text. It reads the projects and
// views once each and searches once, only for text. An unknown project or
// ticket only drops that context. Every row is a local path or an action
// app.js runs through the code that already exists.
func Palette(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q := strings.TrimSpace(units.Clip(r.URL.Query().Get("q"), maxPaletteQuery))
		projects, err := d.R.ListNavProjects(ctx)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		views, err := d.R.ListViews(ctx, d.Actor.ID)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		sortViews(views)
		// The page's project and ticket, when they are real.
		here := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("project")))
		known := false
		for _, p := range projects {
			if p.Key == here {
				known = true
			}
		}
		if !known {
			here = ""
		}
		ticketKey := ""
		if k, ok := core.ParseTicketKey(r.URL.Query().Get("ticket")); ok {
			if t, p, err := d.Core.ResolveTicket(ctx, d.R, k); err == nil {
				ticketKey = p.Key + "-" + strconv.FormatInt(t.Number, 10)
			}
		}
		selected, _ := strconv.Atoi(r.URL.Query().Get("selected"))
		selected = max(selected, 0)
		onList := r.URL.Query().Get("list") == "1"

		var tickets, actions, projs, vs, pages []templates.PaletteOption
		match := func(label string) bool { return q == "" || paletteMatch(q, label) }

		if q != "" {
			res, err := search.Run(ctx, d.RDB, q, paletteTickets)
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			for _, h := range res.Hits[:min(len(res.Hits), paletteTickets)] {
				tickets = append(tickets, templates.PaletteOption{Label: h.Title, Hint: h.Key, Href: "/t/" + h.Key})
			}
		}

		add := func(o templates.PaletteOption) {
			if match(o.Label) {
				actions = append(actions, o)
			}
		}
		add(templates.PaletteOption{Label: "New ticket", Key: "c", Action: "create"})
		add(templates.PaletteOption{Label: "New project", Href: "/projects/new"})
		fields := []struct{ key, one, many string }{
			{"s", "Change status", "Change status"},
			{"p", "Change priority", "Change priority"},
			{"a", "Assign", "Assign"},
			{"m", "Change milestone", "Change milestone"},
			{"l", "Add tags", "Add tags"},
		}
		switch {
		case selected > 0 && onList:
			what := ticketsOf(selected)
			for _, f := range fields {
				label := f.many + "…"
				switch f.key {
				case "s", "p", "m":
					label = f.many + " of " + what + "…"
				case "a":
					label = "Assign " + what + "…"
				case "l":
					label = "Add tags to " + what + "…"
				}
				add(templates.PaletteOption{Label: label, Key: f.key, Field: f.key})
			}
		case ticketKey != "":
			for _, f := range fields {
				add(templates.PaletteOption{Label: f.one + "…", Key: f.key, Field: f.key})
			}
		}
		if onList {
			add(templates.PaletteOption{Label: "Save view…", Action: "save-view"})
		}

		page := func(label, key, href string) {
			if match(label) {
				pages = append(pages, templates.PaletteOption{Label: label, Hint: key, Href: href})
			}
		}
		if here != "" {
			base := "/p/" + here
			page(here+" Brief", "", base+"/brief")
			page(here+" Trail", "", base+"/trail")
			page(here+" Focus", "g f", base)
			page(here+" Board", "g b", base+"/board")
			page(here+" List", "g l", base+"/list")
			page(here+" Runs", "g r", base+"/runs")
			page(here+" Docs", "g d", base+"/docs")
			page(here+" Live", "g v", base+"/live")
			page(here+" Activity", "g a", base+"/activity")
			page(here+" Settings", "", base+"/settings")
		}
		page("Inbox", "g i", "/inbox")
		page("My work", "", "/my")
		// On a project's page g v and g a open the project's own pages.
		global := func(key string) string {
			if here != "" {
				return ""
			}
			return key
		}
		page("Live", global("g v"), "/live")
		page("Activity", global("g a"), "/activity")
		page("Tickets", "", "/list")
		page("Help", "", "/help")
		page("Admin", "", "/admin")
		page("Profile", "", "/profile")

		for _, p := range projects {
			if match(p.Key + " " + p.Name) {
				projs = append(projs, templates.PaletteOption{Label: p.Name, Hint: p.Key, Href: "/p/" + p.Key})
			}
		}
		for _, v := range views {
			if match(v.Name) {
				vs = append(vs, templates.PaletteOption{Label: v.Name, Href: "/views/" + v.ID})
			}
		}

		v := templates.PaletteView{Q: q}
		n := 0
		group := func(name string, opts []templates.PaletteOption) {
			if len(opts) == 0 {
				return
			}
			for i := range opts {
				opts[i].Group = name
			}
			v.Groups = append(v.Groups, templates.PaletteGroup{Name: name, Start: n, Options: opts})
			n += len(opts)
		}
		if q == "" {
			group("Actions", actions)
			group("Pages", pages)
			group("Projects", projs)
			group("Views", vs)
		} else {
			group("Tickets", tickets)
			group("Actions", actions)
			group("Projects", projs)
			group("Views", vs)
			group("Pages", pages)
			group("", []templates.PaletteOption{{Label: `Search for "` + q + `"`, Href: "/search?q=" + url.QueryEscape(q)}})
		}
		w.Header().Set("Cache-Control", "no-store")
		renderPart(w, r, d, http.StatusOK, templates.PaletteOptions(v))
	}
}

func ticketsOf(n int) string {
	if n == 1 {
		return "1 ticket"
	}
	return strconv.Itoa(n) + " tickets"
}

// paletteMatch is whether every word typed is the start of a word of label,
// with case and accents folded, as help search matches.
func paletteMatch(typed, label string) bool {
	words := foldWords(label)
	for _, t := range foldWords(typed) {
		found := false
		for _, w := range words {
			if strings.HasPrefix(w, t) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func foldWords(s string) []string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return strings.FieldsFunc(b.String(), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}
