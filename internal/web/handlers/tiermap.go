package handlers

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// tierRowsOf is a tier map as the form's rows, sorted by harness.
func tierRowsOf(m core.TierMap) []templates.TierRow {
	rows := make([]templates.TierRow, 0, len(m))
	for _, h := range slices.Sorted(maps.Keys(m)) {
		rows = append(rows, templates.TierRow{Harness: h, Design: m[h]["design"], Light: m[h]["light"], Standard: m[h]["standard"], Heavy: m[h]["heavy"]})
	}
	return rows
}

// tierRowsPosted reads the tier map form's rows in order (harness, design,
// light, standard and heavy, one value each per row), drops the row the
// Remove button named (`remove`, its index) and every row with nothing in
// it, and trims what is left. What remains is what the form shows again
// when it is refused, with the rows' indexes the errors use.
func tierRowsPosted(r *http.Request) []templates.TierRow {
	_ = r.ParseForm()
	f := r.PostForm
	rm := -1
	if n, err := strconv.Atoi(f.Get("remove")); err == nil {
		rm = n
	}
	at := func(name string, i int) string {
		if v := f[name]; i < len(v) {
			return strings.TrimSpace(v[i])
		}
		return ""
	}
	var rows []templates.TierRow
	for i := range len(f["harness"]) {
		row := templates.TierRow{Harness: at("harness", i), Design: at("design", i), Light: at("light", i), Standard: at("standard", i), Heavy: at("heavy", i)}
		if i == rm || row == (templates.TierRow{}) {
			continue
		}
		rows = append(rows, row)
	}
	return rows
}

// tierMapOf is the rows as the JSON a project stores (core turns the
// default's into ""), or the errors to show: `tier_map.N` under row N.
// Core's own refusals (too many harnesses, a long model) come back from
// UpdateProject under `tier_map`.
func tierMapOf(rows []templates.TierRow) (string, map[string]string) {
	m := core.TierMap{}
	errs := map[string]string{}
	for i, row := range rows {
		key := "tier_map." + strconv.Itoa(i)
		models := map[string]string{}
		for j, tier := range core.Tiers {
			if v := row.Models()[j]; v != "" {
				models[tier] = v
			}
		}
		switch {
		case row.Harness == "":
			errs[key] = "Name the harness."
		case len(models) == 0:
			errs[key] = "Each harness needs at least one model."
		case m[row.Harness] != nil:
			errs[key] = "Name each harness once."
		default:
			m[row.Harness] = models
		}
	}
	if len(errs) > 0 {
		return "", errs
	}
	return m.String(), nil
}
