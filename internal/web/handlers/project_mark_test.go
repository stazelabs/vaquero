package handlers_test

import "testing"

// VAQ-251: every page under /p/{key} carries the project marker the
// keyboard shortcuts read; pages outside a project carry none.
func TestProjectPagesCarryProject(t *testing.T) {
	_, c, _, _ := gitWorld(t)
	for _, path := range []string{"/p/VAQ/files/README.md", "/p/VAQ/settings", "/p/VAQ/new"} {
		r := c.Get(path)
		if r.Status != 200 {
			t.Fatalf("%s: %d", path, r.Status)
		}
		contains(t, r.Body, `data-project="VAQ"`)
	}
	for _, path := range []string{"/projects/new", "/admin"} {
		r := c.Get(path)
		lacks(t, r.Body, `data-project="`)
	}
}
