package db_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// auditSQL is a named query's text from queries/audits.sql, with sqlc's
// arguments turned into ?.
func auditSQL(t *testing.T, name string) string {
	t.Helper()
	return namedSQL(t, "audits.sql", name)
}

// namedSQL is a named query's text from queries/{file}, with sqlc's
// arguments turned into ?.
func namedSQL(t *testing.T, file, name string) string {
	t.Helper()
	raw, err := os.ReadFile("queries/" + file)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(raw), "-- name: "+name+" ")
	if !ok {
		t.Fatalf("no %s", name)
	}
	_, rest, _ = strings.Cut(rest, "\n") // the rest of the name line: ":many"
	if i := strings.Index(rest, "-- name:"); i >= 0 {
		rest = rest[:i]
	}
	var body []string
	for line := range strings.SplitSeq(rest, "\n") {
		if !strings.HasPrefix(line, "--") && strings.TrimSpace(line) != "" {
			body = append(body, line)
		}
	}
	return regexp.MustCompile(`sqlc\.arg\(\w+\)`).ReplaceAllString(strings.Join(body, "\n"), "?")
}

// VAQ-105, AC-R5: the audit reads are indexed. The latest per kind goes
// through audits_project_kind and the merge count through events_kind,
// and neither scans events or audits.
func TestAuditsReadIsIndexed(t *testing.T) {
	w := newWorld(t)
	for name, tc := range map[string]struct {
		args []any
		want string
	}{
		"ListLatestAudits":    {[]any{"p"}, "audits_project_kind"},
		"ListAuditHistory":    {[]any{"p", "qa", 20}, "audits_project_kind"},
		"CountRunMergesSince": {[]any{"p", "2026-01-01T00:00:00Z"}, "events_kind"},
	} {
		t.Run(name, func(t *testing.T) {
			plan := explain(t, w, auditSQL(t, name), tc.args...)
			if !strings.Contains(plan, tc.want) {
				t.Errorf("plan doesn't use %s:\n%s", tc.want, plan)
			}
			for _, bad := range []string{"SCAN events", "SCAN audits", "SCAN a ", "SCAN b "} {
				if strings.Contains(plan, bad) {
					t.Errorf("plan has %q:\n%s", bad, plan)
				}
			}
		})
	}
}

// VAQ-336: a file view's Tickets panel reaches the references to one path
// through the project's tickets and ticket_refs' (ticket_id, target)
// unique index; it never scans ticket_refs, so no index on target is
// needed.
func TestRefsToFileIsIndexed(t *testing.T) {
	w := newWorld(t)
	plan := explain(t, w, namedSQL(t, "refs.sql", "ListRefsToFile"), "p", "docs/spec.md")
	if !strings.Contains(plan, "SEARCH r USING") || strings.Contains(plan, "SCAN r") || strings.Contains(plan, "SCAN ticket_refs") {
		t.Errorf("plan scans ticket_refs:\n%s", plan)
	}
}
