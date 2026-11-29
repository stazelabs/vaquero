package handlers

import (
	"net/http"

	"github.com/stazelabs/vaquero/internal/board"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// liveStreamRead is how many of the newest events the stream folds
// (X-R2).
const liveStreamRead = 200

// Live is GET /live: the counts, who is working, what waits on the owner
// and the folded stream, for every project (VAQ-176).
func Live(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if v, ok := liveView(w, r, d, nil); ok {
			render(w, r, d, http.StatusOK, templates.LivePage(v))
		}
	}
}

// LiveFragment is #live alone, for its live refresh.
func LiveFragment(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if v, ok := liveView(w, r, d, nil); ok {
			renderPart(w, r, d, http.StatusOK, templates.LiveSection(v))
		}
	}
}

// ProjectLive is GET /p/{key}/live.
func ProjectLive(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		if v, ok := liveView(w, r, d, &p); ok {
			render(w, r, d, http.StatusOK, templates.LivePage(v))
		}
	}
}

// ProjectLiveFragment is a project's #live alone.
func ProjectLiveFragment(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		if v, ok := liveView(w, r, d, &p); ok {
			renderPart(w, r, d, http.StatusOK, templates.LiveSection(v))
		}
	}
}

// liveView reads Live: the board's reads, then the newest events folded.
// ok is false once an error answer is written.
func liveView(w http.ResponseWriter, r *http.Request, d Deps, p *gen.Project) (templates.LiveView, bool) {
	ctx := r.Context()
	v := templates.LiveView{Project: p, FullHistory: "/activity", Wall: r.URL.Query().Get("wall") == "1"}
	id := ""
	f := appdb.EventFilter{Limit: liveStreamRead}
	if p != nil {
		id, f.ProjectID = p.ID, p.ID
		v.FullHistory = "/p/" + p.Key + "/activity"
	}
	live, err := board.LoadLive(ctx, d.R, d.files(), d.Now(), id)
	if err != nil {
		serverError(w, r, d, err)
		return v, false
	}
	v.Live = live
	rows, _, err := appdb.ListEventsFiltered(ctx, d.RDB, f)
	if err != nil {
		serverError(w, r, d, err)
		return v, false
	}
	views, err := rawEventViews(ctx, d, rows)
	if err != nil {
		serverError(w, r, d, err)
		return v, false
	}
	v.Stream = templates.FoldStream(views, templates.StreamGap)
	if len(v.Stream) > templates.StreamShown {
		v.Stream = v.Stream[:templates.StreamShown]
	}
	return v, true
}
