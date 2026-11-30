package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/units"
)

// suggestMax is how many tickets the editor's list offers.
const suggestMax = 8

// suggestKeyRe is a typed token, key first: AA-R2's upper-case prefix and
// whatever follows it (AD-R9).
var suggestKeyRe = regexp.MustCompile(`^([A-Z][A-Z0-9]{0,9})-(.*)$`)

type suggestion struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// SuggestTickets answers the Markdown editor's ticket suggestions (AD-R10).
// ?q= is "KEY-" and a number prefix or title words. ?project= is the page's
// project, kept for the page's sake: the key decides the project. A key
// that names no project, in any state, or a malformed q answers an empty
// list. Reads only.
func SuggestTickets(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		out := []suggestion{}
		q := units.Clip(norm.NFC.String(strings.TrimSpace(r.URL.Query().Get("q"))), maxTargetText)
		m := suggestKeyRe.FindStringSubmatch(q)
		if m == nil {
			api.WriteJSON(w, http.StatusOK, map[string]any{"tickets": out})
			return
		}
		target, err := d.R.GetProjectByKey(r.Context(), m[1])
		if errors.Is(err, sql.ErrNoRows) {
			api.WriteJSON(w, http.StatusOK, map[string]any{"tickets": out})
			return
		}
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		arg := gen.ListLinkTargetsParams{Key: target.Key}
		var old []gen.ListOldKeyTargetsRow
		rest := strings.TrimSpace(m[2])
		if rest != "" && strings.Trim(rest, "0123456789") == "" {
			n := strings.TrimLeft(rest, "0")
			if n == "" {
				api.WriteJSON(w, http.StatusOK, map[string]any{"tickets": out})
				return
			}
			arg.NumPrefix, arg.Exact = n, n
			old, err = d.R.ListOldKeyTargets(r.Context(), gen.ListOldKeyTargetsParams{ProjectID: target.ID, NumPrefix: n, Exact: n})
			if err != nil {
				serverError(w, r, d, err)
				return
			}
		} else {
			arg.Title = rest
		}
		rows, err := d.R.ListLinkTargets(r.Context(), arg)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		// An old key typed in full goes first, under the key it has now;
		// the others follow the current tickets. Each ticket once.
		seen := map[string]bool{}
		add := func(project string, number int64, title string) {
			key := core.TicketKey{Project: project, Number: number}.String()
			if len(out) < suggestMax && !seen[key] {
				seen[key] = true
				out = append(out, suggestion{Key: key, Title: title})
			}
		}
		for _, o := range old {
			if o.Exact {
				add(o.ProjectKey, o.Number, o.Title)
			}
		}
		for _, row := range rows {
			add(row.ProjectKey, row.Number, row.Title)
		}
		for _, o := range old {
			add(o.ProjectKey, o.Number, o.Title)
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"tickets": out})
	}
}
