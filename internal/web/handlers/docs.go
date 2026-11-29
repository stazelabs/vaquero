package handlers

import (
	"context"
	"errors"
	"maps"
	"net/http"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// Docs is GET /p/{key}/docs (VAQ-175, ruling V-R6): the Markdown files on
// the project's main branch by folder, each opening the file view, then
// the repo paths its tickets reference. It runs git, under statusTimeout;
// every state (no repository, git missing or unreadable, no Markdown
// files) is the page's own line, not an error status.
func Docs(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		v := templates.DocsView{Project: p, Max: gitread.MaxDocs}
		refs, err := d.R.ListProjectRepoRefs(r.Context(), p.ID)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		at := map[string]int{}
		for _, ref := range refs {
			if !gitread.ValidPath(ref.Target) {
				continue
			}
			i, seen := at[ref.Target]
			if !seen {
				i = len(v.Referenced)
				at[ref.Target] = i
				v.Referenced = append(v.Referenced, templates.DocRef{Path: ref.Target, URL: fileURL(p.Key, ref.Target, "")})
			}
			key := p.Key + "-" + strconv.FormatInt(ref.Number, 10)
			v.Referenced[i].Tickets = append(v.Referenced[i].Tickets, templates.DocTicket{Key: key, URL: "/t/" + key})
		}
		if p.RepoPath == "" {
			v.NoRepo = true
			render(w, r, d, http.StatusOK, templates.DocsPage(v))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), statusTimeout)
		defer cancel()
		repo, f := openRepo(ctx, d, p)
		if f != nil {
			v.Problem = f.Message
			render(w, r, d, http.StatusOK, templates.DocsPage(v))
			return
		}
		paths, more, err := repo.Docs(ctx)
		if errors.Is(err, gitread.ErrNoRev) {
			// No main branch, or one with no commit yet: nothing on main.
			paths, more, err = nil, false, nil
		}
		if err != nil {
			f := repoTrouble(ctx, d, p, err)
			if f == nil {
				serverError(w, r, d, err)
				return
			}
			v.Problem = f.Message
			render(w, r, d, http.StatusOK, templates.DocsPage(v))
			return
		}
		v.More = more
		v.Empty = len(paths) == 0
		// Paths come sorted, but a folder's files aren't contiguous
		// (docs/a.md, docs/sub/b.md, docs/z.md): group by folder, the root
		// first, then the folders in order.
		byDir := map[string][]templates.DocFile{}
		for _, name := range paths {
			dir := pathpkg.Dir(name)
			if dir == "." {
				dir = ""
			}
			byDir[dir] = append(byDir[dir], templates.DocFile{Name: name[strings.LastIndexByte(name, '/')+1:], Path: name, URL: fileURL(p.Key, name, "")})
		}
		for _, dir := range slices.Sorted(maps.Keys(byDir)) {
			v.Groups = append(v.Groups, templates.DocGroup{Dir: dir, Files: byDir[dir]})
		}
		render(w, r, d, http.StatusOK, templates.DocsPage(v))
	}
}
