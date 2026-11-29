package board

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/units"
)

// Filter narrows the board and list views. It lives in the page's query
// string, so a filtered view can be bookmarked.
type Filter struct {
	Mine, Agents bool
	Tag          string // "" any
	Priority     int64  // -1 any; 0 none .. 4 low
	Milestone    string // "" any; "none"; or a milestone id
	Assignee     string // "" any; an actor id
	Category     string // "" any; one of core.Categories
	Status       string // "" any; a status id (the list only: Focus and the board drop it)
	// By and Sort arrange the list (AB-R5; the list only): By groups by
	// "priority", "assignee" or "milestone" ("" is status), Sort orders the
	// rows by "priority", "status", "assignee" or "milestone" ("" is board
	// order). Neither narrows anything.
	By, Sort string
	// Projects are the project ids a list across projects covers (AB-R7;
	// the list only, `project=` repeated, at most MaxProjects). None means
	// the one project of the page, or on /list every project not archived.
	Projects []string
}

// MaxProjects bounds Filter.Projects.
const MaxProjects = 50

// maxValue bounds a filter value read from a URL, in characters.
const maxValue = 100

// ParseFilter reads a filter from a query string. A malformed or
// out-of-range value means "any"; an unknown id or tag is kept and simply
// matches nothing. Only the first of a repeated key counts.
func ParseFilter(q url.Values) Filter {
	f := Filter{Priority: -1}
	f.Mine = truthy(q.Get("mine"))
	f.Agents = truthy(q.Get("agents"))
	f.Tag = clip(q.Get("tag"))
	f.Milestone = clip(q.Get("milestone"))
	f.Assignee = clip(q.Get("assignee"))
	if n, err := strconv.ParseInt(q.Get("priority"), 10, 64); err == nil && n >= 0 && n <= 4 {
		f.Priority = n
	}
	f.Status = clip(q.Get("status"))
	if v := q.Get("by"); validBy(v) {
		f.By = v
	}
	if v := q.Get("sort"); validSort(v) {
		f.Sort = v
	}
	for _, id := range q["project"] {
		id = clip(id)
		if id != "" && !slices.Contains(f.Projects, id) && len(f.Projects) < MaxProjects {
			f.Projects = append(f.Projects, id)
		}
	}
	if c := q.Get("category"); slices.Contains(core.Categories, c) {
		f.Category = c
	}
	return f
}

func truthy(s string) bool { return s != "" && s != "0" && s != "false" }

func clip(s string) string {
	s = strings.TrimSpace(s)
	return units.Clip(s, maxValue)
}

// Query is the filter as a query string; ParseFilter reads it back.
func (f Filter) Query() url.Values {
	q := url.Values{}
	if f.Mine {
		q.Set("mine", "1")
	}
	if f.Agents {
		q.Set("agents", "1")
	}
	if f.Tag != "" {
		q.Set("tag", f.Tag)
	}
	if f.Priority >= 0 {
		q.Set("priority", strconv.FormatInt(f.Priority, 10))
	}
	if f.Milestone != "" {
		q.Set("milestone", f.Milestone)
	}
	if f.Assignee != "" {
		q.Set("assignee", f.Assignee)
	}
	if f.Category != "" {
		q.Set("category", f.Category)
	}
	if f.Status != "" {
		q.Set("status", f.Status)
	}
	if len(f.Projects) > 0 {
		ids := slices.Clone(f.Projects)
		slices.Sort(ids)
		q["project"] = ids
	}
	if f.By != "" {
		q.Set("by", f.By)
	}
	if f.Sort != "" {
		q.Set("sort", f.Sort)
	}
	return q
}

// With is the filter with one key set to value ("" clears it): the target
// of a chip.
func (f Filter) With(key, value string) Filter {
	q := f.Query()
	if value == "" {
		q.Del(key)
	} else {
		q.Set(key, value)
	}
	return ParseFilter(q)
}

// ForBoard is the filter as Focus and the board read it: without the
// list's By and Sort (and, with lists across projects, their projects).
func (f Filter) ForBoard() Filter {
	f.By, f.Sort, f.Projects = "", "", nil
	return f
}

// ForSpanning is the filter as a list across projects reads it (AB-R7): a
// status is one project's and a milestone too, so both go, except "no
// milestone", which means the same everywhere.
func (f Filter) ForSpanning() Filter {
	f.Status = ""
	if f.Milestone != "none" {
		f.Milestone = ""
	}
	return f
}

// WithProjects is the filter covering exactly ids ("" or none: the page's
// default projects).
func (f Filter) WithProjects(ids []string) Filter {
	f.Projects = slices.Clone(ids)
	return f
}

// Arrangement is how the list groups and orders its cards under f.
func (f Filter) Arrangement(spanning bool) Arrangement {
	return Arrangement{By: f.By, Sort: f.Sort, Spanning: spanning}
}

// Active says whether anything is being filtered.
func (f Filter) Active() bool { return len(f.ForBoard().Query()) > 0 }
