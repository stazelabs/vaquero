package handlers

import (
	"net/http"
	"strings"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// Nav gives each request its place, from the path (ruling T-R2), and the
// sidebar's reader, run once on first use (templates.WithNav): a fragment
// or an API call never reads it. A failed read is logged here and the
// page draws an empty project list.
func Nav(d Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			// Hosted mode, signed out (a public page): nothing to read.
			if templates.SignInOn(ctx) && !templates.SignedIn(ctx) {
				next.ServeHTTP(w, r)
				return
			}
			r = r.WithContext(templates.WithNav(ctx, placeOf(r.URL.Path), func() (templates.Nav, error) {
				rows, err := d.R.ListNavProjects(ctx)
				if err != nil {
					if ctx.Err() == nil {
						d.Logger.WarnContext(ctx, "read sidebar", "err", err)
					}
					return templates.Nav{}, err
				}
				n := templates.Nav{Projects: make([]templates.NavProject, 0, len(rows))}
				for _, p := range rows {
					n.Projects = append(n.Projects, templates.NavProject{Key: p.Key, Name: p.Name,
						Icon: templates.ProjectIconView{ID: p.ID, Key: p.Key, Name: p.Name, Kind: p.IconKind, Glyph: p.IconGlyph}})
				}
				// Saved views (AB-R9), the acting actor's; a failed read keeps
				// the rest and shows no group.
				if vs, err := d.R.ListViews(ctx, d.Actor.ID); err != nil {
					if ctx.Err() == nil {
						d.Logger.WarnContext(ctx, "read views", "err", err)
					}
				} else {
					sortViews(vs)
					for _, v := range vs {
						n.Views = append(n.Views, templates.NavView{ID: v.ID, Name: v.Name})
					}
				}
				// A failed count keeps the projects and shows no count.
				if c, err := d.R.CountInbox(ctx); err != nil {
					if ctx.Err() == nil {
						d.Logger.WarnContext(ctx, "read inbox count", "err", err)
					}
				} else {
					n.InboxCount = int(c)
				}
				// A failed Now read keeps the rest and shows no group.
				n.At = d.Now()
				if ss, err := board.LoadNow(ctx, d.R, n.At); err != nil {
					if ctx.Err() == nil {
						d.Logger.WarnContext(ctx, "read now", "err", err)
					}
				} else {
					n.Now = ss
				}
				return n, nil
			}))
			next.ServeHTTP(w, r)
		})
	}
}

// placeOf is the place path names: /p/{key} is the project's Focus,
// /p/{key}/board, /list and /settings those views, any other page of a
// project the project alone; a ticket page names its project once read;
// /views/{id} marks that saved view.
func placeOf(path string) templates.Place {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch parts[0] {
	case "p":
		if len(parts) < 2 || parts[1] == "" {
			return templates.Place{}
		}
		pl := templates.Place{Project: strings.ToUpper(parts[1])}
		switch {
		case len(parts) == 2:
			pl.View = "focus"
		case len(parts) >= 3 && parts[2] == "runs":
			pl.View = "runs"
		case len(parts) >= 3 && parts[2] == "settings":
			pl.View = "settings"
		case len(parts) == 3 && (parts[2] == "board" || parts[2] == "list" || parts[2] == "docs" || parts[2] == "live"):
			pl.View = parts[2]
		case len(parts) >= 3 && parts[2] == "activity":
			pl.View = "live" // Live's full history (W-R9)
		}
		return pl
	case "t":
		return templates.Place{View: "ticket"}
	case "live", "activity":
		return templates.Place{View: "live"}
	case "views":
		if len(parts) >= 2 {
			return templates.Place{ViewID: parts[1]}
		}
	case "inbox", "my", "search", "help", "profile":
		return templates.Place{View: parts[0]}
	}
	return templates.Place{}
}

// NowFragment is the sidebar's Now group alone (VAQ-233), for its live
// refresh: empty when no session is live, so the group leaves. A failed
// read answers an error, which htmx doesn't swap, so the group stays.
func NowFragment(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		now := d.Now()
		ss, err := board.LoadNow(r.Context(), d.R, now)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		renderPart(w, r, d, http.StatusOK, templates.NowGroup(ss, now))
	}
}
