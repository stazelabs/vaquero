package board

import (
	"context"
	"slices"
	"strings"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
)

// LoadSpanning reads the list over several projects (AB-R7): each project's
// LoadList (its statuses, tickets and tags, plus readiness for a workflow
// project, so a fixed number of reads per project), the cards as one run in
// project order then board order, ready for Arrange with Spanning set, and
// the tags of them all, sorted. The filter is read through ForSpanning.
func LoadSpanning(ctx context.Context, q *gen.Queries, files readiness.Files, projects []gen.Project, owner gen.Actor, f Filter) ([]Card, []string, error) {
	f = f.ForSpanning()
	ps := slices.Clone(projects)
	slices.SortFunc(ps, func(a, b gen.Project) int { return strings.Compare(a.Key, b.Key) })
	var cards []Card
	seen := map[string]bool{}
	var tags []string
	for _, p := range ps {
		cols, names, err := LoadList(ctx, q, files, p, owner, f)
		if err != nil {
			return nil, nil, err
		}
		for _, c := range cols {
			for _, k := range c.Cards {
				k.Spanning = true
				cards = append(cards, k)
			}
		}
		for _, n := range names {
			if !seen[n] {
				seen[n] = true
				tags = append(tags, n)
			}
		}
	}
	slices.Sort(tags)
	return cards, tags, nil
}
