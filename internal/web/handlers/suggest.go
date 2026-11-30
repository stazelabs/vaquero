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

// SuggestTickets answers the Markdown editor's ticket suggestions (AD-R10):
// ?q= is "KEY-" and a number prefix or title words, ?project= the page's
// project, whose tickets come first. A key that names no project, in any
// state, or a malformed q answers an empty list. Reads only.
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
		// The page's project only orders; an unknown one loses that.
		if home, err := d.R.GetProjectByKey(r.Context(), r.URL.Query().Get("project")); err == nil {
			arg.HomeID = home.ID
		} else if !errors.Is(err, sql.ErrNoRows) {
			serverError(w, r, d, err)
			return
		}
		rest := strings.TrimSpace(m[2])
		if rest != "" && strings.Trim(rest, "0123456789") == "" {
			n := strings.TrimLeft(rest, "0")
			if n == "" {
				api.WriteJSON(w, http.StatusOK, map[string]any{"tickets": out})
				return
			}
			arg.NumPrefix, arg.Exact = n, n
		} else {
			arg.Title = rest
		}
		rows, err := d.R.ListLinkTargets(r.Context(), arg)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		for _, row := range rows {
			if len(out) == suggestMax {
				break
			}
			out = append(out, suggestion{Key: core.TicketKey{Project: row.ProjectKey, Number: row.Number}.String(), Title: row.Title})
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"tickets": out})
	}
}
