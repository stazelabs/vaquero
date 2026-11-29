package templates

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	formTag     = regexp.MustCompile(`(?s)<form\b[^>]*?>`)
	destructive = regexp.MustCompile(`action=\{[^}]*"[^"]*(/delete|/remove|/revoke|/withdraw|/key)"\s*\)?\s*\}`)
	mergePost   = regexp.MustCompile(`name="merge"\s+value="1"`)
)

// confirmProblems lists the forms of a .templ source that are destructive
// (AA-R15: an action ending in /delete, /remove, /revoke, /withdraw or
// /key, or one that posts merge=1) and carry no data-confirm.
func confirmProblems(src string) []string {
	var out []string
	for _, loc := range formTag.FindAllStringIndex(src, -1) {
		tag := src[loc[0]:loc[1]]
		if strings.Contains(tag, "data-confirm") || !destructive.MatchString(tag) {
			continue
		}
		out = append(out, tag)
	}
	// A merge form's hidden field sits inside the form: look at the
	// form's whole body.
	for _, loc := range formTag.FindAllStringIndex(src, -1) {
		end := strings.Index(src[loc[1]:], "</form>")
		if end < 0 {
			continue
		}
		tag, body := src[loc[0]:loc[1]], src[loc[1]:loc[1]+end]
		if mergePost.MatchString(body) && !strings.Contains(tag, "data-confirm") {
			out = append(out, tag)
		}
	}
	return out
}

// AA-R15: every destructive form asks in the one confirm dialog.
func TestDestructiveFormsConfirm(t *testing.T) {
	// The checker catches what it should.
	for name, src := range map[string]string{
		"delete":   `<form method="post" action={ templ.SafeURL("/p/" + key + "/tags/" + id + "/delete") }>`,
		"remove":   `<form method="post" action={ templ.SafeURL("/t/" + k + "/refs/" + id + "/remove") }>`,
		"revoke":   `<form method="post" action={ templ.SafeURL("/admin/tokens/" + id + "/revoke") } class="x">`,
		"withdraw": `<form method="post" action={ templ.SafeURL("/inbox/" + id + "/withdraw") }>`,
		"key":      `<form method="post" action={ templ.SafeURL("/p/" + key + "/key") }>`,
		"merge":    `<form method="post" action={ templ.SafeURL("/p/x/rename") }><input type="hidden" name="merge" value="1"/></form>`,
	} {
		if len(confirmProblems(src)) != 1 {
			t.Errorf("%s: the checker misses an unconfirmed form", name)
		}
	}
	if p := confirmProblems(`<form method="post" action={ templ.SafeURL("/p/" + key + "/key") } data-confirm={ "Change?" }>`); len(p) != 0 {
		t.Errorf("a confirmed form is flagged: %v", p)
	}
	files, err := filepath.Glob("*.templ")
	if err != nil || len(files) == 0 {
		t.Fatalf("%v %v", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range confirmProblems(string(b)) {
			t.Errorf("%s: a destructive form asks nothing: %s", f, p)
		}
	}
}
