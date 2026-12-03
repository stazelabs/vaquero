package handlers_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-343: the owner takes a preimport snapshot through the API; any other
// kind, and anyone but the owner, is refused and nothing is saved.
func TestAPIBackupSnapshot(t *testing.T) {
	e := webtest.New(t)
	tok := e.Token(t)
	c := e.Client()
	backups := func() []appdb.BackupInfo {
		t.Helper()
		all, err := appdb.ListBackups(e.Deps.BackupDir)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return all
	}
	fail := func(r *webtest.Response, status int, code, msg string) {
		t.Helper()
		var f api.Failure
		decode(t, r.Body, &struct{ Error *api.Failure }{&f})
		if r.Status != status || f.Code != code || !strings.Contains(f.Message, msg) {
			t.Fatalf("%d %q", r.Status, r.Body)
		}
	}

	fail(c.API("POST", "/api/v1/backups/snapshot", tok, map[string]string{"kind": "manual"}), 422, "invalid", "The kind is preimport.")
	fail(c.API("POST", "/api/v1/backups/snapshot", tok, map[string]string{}), 422, "invalid", "The kind is preimport.")
	c.Agent = "builder"
	fail(c.API("POST", "/api/v1/backups/snapshot", tok, map[string]string{"kind": "preimport"}), 403, "forbidden", "Only the owner can take a snapshot.")
	c.Agent = ""
	bot, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "ci-bot")
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := e.Deps.Core.CreateToken(bg, e.Deps.Actor.ID, bot.ID, "ci")
	if err != nil {
		t.Fatal(err)
	}
	fail(c.API("POST", "/api/v1/backups/snapshot", raw, map[string]string{"kind": "preimport"}), 403, "forbidden", "Only the owner")
	if n := len(backups()); n != 0 {
		t.Fatalf("%d snapshots after refusals", n)
	}

	r := c.API("POST", "/api/v1/backups/snapshot", tok, map[string]string{"kind": "preimport"})
	var s api.Snapshot
	decode(t, r.Body, &s)
	if r.Status != 201 || s.Kind != "preimport" || !strings.HasPrefix(s.Name, "vaquero-preimport-") || s.Size <= 0 {
		t.Fatalf("%d %q", r.Status, r.Body)
	}
	all := backups()
	if len(all) != 1 || all[0].Name != s.Name || all[0].Kind != appdb.KindPreImport {
		t.Fatalf("%+v", all)
	}
}
