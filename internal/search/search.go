// Package search turns what a person types into a safe full-text query and
// runs it over ticket titles, descriptions and comments.
//
// Terms and MatchQuery make safe FTS5 terms; Run puts typed keys and bare
// numbers first, then text matches.
package search

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// maxTerms bounds how many words of a long query are searched for.
const maxTerms = 20

// MatchQuery turns typed text into an FTS5 query: Terms, all of them
// required. No FTS5 syntax survives, so no input is a syntax error. ""
// means there is nothing to search for.
func MatchQuery(typed string) string {
	return strings.Join(Terms(typed), " ")
}

// Terms turns typed text into quoted FTS5 prefix terms ("colum"*): the
// text is put in NFC first, then each run of letters, digits and combining
// marks is a term (so a decomposed "résumé" stays one word) if it holds
// a letter or digit, at most maxTerms of them. A term holds no quote, star
// or other syntax.
//
// NFC is applied here, on the query side, and by core when it writes
// titles, descriptions and comments. Accented Latin text stored decomposed
// before core normalised still matches: the indexes' unicode61 tokenizer
// with remove_diacritics 2 folds Latin letters' diacritics, so both
// spellings index as the same token, and no migration or reindex is
// needed. Decomposed text in other scripts isn't folded that way and may
// not match until it is saved again.
func Terms(typed string) []string {
	typed = norm.NFC.String(typed)
	words := strings.FieldsFunc(typed, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.M, r)
	})
	// A run of combining marks alone (a stray accent) is no word.
	words = slices.DeleteFunc(words, func(w string) bool {
		return !strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
	})
	if len(words) > maxTerms {
		words = words[:maxTerms]
	}
	terms := make([]string, len(words))
	for i, w := range words {
		terms[i] = `"` + w + `"*`
	}
	return terms
}

// Part is a piece of a snippet; Mark is a matched word.
type Part struct {
	Text string
	Mark bool
}

// Hit is one matching ticket.
type Hit struct {
	Key, Title, Status, Category string
	Snippet                      []Part
	// The ticket's project, for its icon beside the key.
	ProjectID, ProjectKey, ProjectName, IconKind, IconGlyph string
}

// Result is a search's hits, best first, and how many tickets matched in
// all (Total may be more than the hits shown).
type Result struct {
	Hits  []Hit
	Total int
}

// Run searches for typed through db (the reader pool). Nothing to search
// for gives no hits.
func Run(ctx context.Context, db *sql.DB, typed string, limit int64) (Result, error) {
	// A repeated word adds nothing but work.
	var terms []string
	for _, t := range Terms(typed) {
		if !slices.ContainsFunc(terms, func(o string) bool { return strings.EqualFold(o, t) }) {
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		return Result{}, nil
	}
	keyHits, err := keyHits(ctx, db, typed)
	if err != nil {
		return Result{}, err
	}
	rows, err := appdb.SearchTickets(ctx, db, terms, limit+int64(len(keyHits)))
	if err != nil {
		return Result{}, err
	}
	var res Result
	var textTotal int
	for _, r := range rows {
		textTotal = int(r.Total)
	}
	// The key hits come first, once; the text matches follow without them.
	var ids []string
	for _, k := range keyHits {
		res.Hits = append(res.Hits, k.hit)
		ids = append(ids, k.id)
	}
	matched, err := appdb.SearchMatching(ctx, db, terms, ids)
	if err != nil {
		return Result{}, err
	}
	res.Total = textTotal
	for _, k := range keyHits {
		if !matched[k.id] {
			res.Total++
		}
	}
	isKey := map[string]bool{}
	for _, k := range keyHits {
		isKey[k.hit.Key] = true
	}
	for _, r := range rows {
		key := core.TicketKey{Project: r.ProjectKey, Number: r.Number}.String()
		if isKey[key] {
			continue
		}
		res.Hits = append(res.Hits, Hit{
			Key:      key,
			Title:    r.Title,
			Status:   r.StatusName,
			Category: r.StatusCategory,
			Snippet:  parts(r.Snippet),

			ProjectID:   r.ProjectID,
			ProjectKey:  r.ProjectKey,
			ProjectName: r.ProjectName,
			IconKind:    r.IconKind,
			IconGlyph:   r.IconGlyph,
		})
	}
	if int64(len(res.Hits)) > limit {
		res.Hits = res.Hits[:limit]
	}
	return res, nil
}

type keyHit struct {
	id  string
	hit Hit
}

// keyHits reads the tickets a typed ticket key (any case, leading zeros,
// an old key) or bare number names. An explicit key finds a ticket in an
// archived project too; a bare number lists non-archived projects only.
func keyHits(ctx context.Context, db *sql.DB, typed string) ([]keyHit, error) {
	typed = strings.TrimSpace(norm.NFC.String(typed))
	q := gen.New(db)
	var out []keyHit
	add := func(id, title, body, status, category, pid, pkey, pname, kind, glyph string, n int64) {
		for _, o := range out {
			if o.id == id {
				return
			}
		}
		out = append(out, keyHit{id: id, hit: Hit{
			Key: core.TicketKey{Project: pkey, Number: n}.String(), Title: title, Status: status, Category: category,
			Snippet:   parts(appdb.SnippetOpening(body)),
			ProjectID: pid, ProjectKey: pkey, ProjectName: pname, IconKind: kind, IconGlyph: glyph,
		}})
	}
	if k, ok := core.ParseTicketKey(typed); ok {
		rows, err := q.SearchKeyHits(ctx, gen.SearchKeyHitsParams{ProjectKey: k.Project, Number: k.Number})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			add(r.ID, r.Title, r.Body, r.StatusName, r.StatusCategory, r.ProjectID, r.ProjectKey, r.ProjectName, r.IconKind, r.IconGlyph, r.Number)
		}
		return out, nil
	}
	if n, err := strconv.ParseInt(typed, 10, 64); err == nil && n > 0 && !strings.ContainsFunc(typed, func(r rune) bool { return r < '0' || r > '9' }) {
		rows, err := q.SearchNumberHits(ctx, n)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			add(r.ID, r.Title, r.Body, r.StatusName, r.StatusCategory, r.ProjectID, r.ProjectKey, r.ProjectName, r.IconKind, r.IconGlyph, r.Number)
		}
	}
	return out, nil
}

// parts splits a snippet at its \x02 (start) and \x03 (end) markers.
func parts(s string) []Part {
	var out []Part
	mark := false
	for s != "" {
		sep := "\x02"
		if mark {
			sep = "\x03"
		}
		text, rest, found := strings.Cut(s, sep)
		if text != "" {
			out = append(out, Part{Text: text, Mark: mark})
		}
		if !found {
			break
		}
		s, mark = rest, !mark
	}
	return out
}
