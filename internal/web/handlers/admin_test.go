package handlers_test

import (
	"html"
	"maps"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/config"
	"github.com/stazelabs/vaquero/internal/config/configtest"
	"github.com/stazelabs/vaquero/internal/version"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

func TestAdminHome(t *testing.T) {
	e := webtest.New(t)
	c := e.Client()
	contains(t, c.Get("/").Body, `href="/admin"`)
	page := c.Get("/admin").Body
	contains(t, page, version.Version, e.Deps.Cfg.DataDir, "Schema version", `href="/admin/tokens"`)
}

var tokenRe = regexp.MustCompile(`vq_[A-Za-z0-9_-]{43}`)

func TestTokensPageCreateShowsOnce(t *testing.T) {
	e := webtest.New(t)
	c := e.Client()
	r := c.Post("/admin/tokens", url.Values{"name": {"ci runner"}})
	if r.Status != 201 {
		t.Fatalf("%d", r.Status)
	}
	raw := tokenRe.FindString(r.Body)
	if raw == "" {
		t.Fatal("token not shown")
	}
	contains(t, r.Body, "Copy this token now. It won")
	list := c.Get("/admin/tokens").Body
	contains(t, list, "ci runner", raw[:9])
	if strings.Contains(list, raw) {
		t.Fatal("token shown again")
	}
	if r := c.API("GET", "/api/v1/me", raw, nil); r.Status != 200 {
		t.Fatalf("new token refused: %d", r.Status)
	}
	if r := c.Post("/admin/tokens", url.Values{"name": {" "}}); r.Status != 422 || !strings.Contains(r.Body, "Name the token.") {
		t.Fatalf("%d", r.Status)
	}
}

func TestTokenRevokeStopsAPI(t *testing.T) {
	e := webtest.New(t)
	raw := e.Token(t)
	toks, _ := e.Deps.R.ListTokens(bg)
	c := e.Client()
	r := c.Post("/admin/tokens/"+toks[0].ID+"/revoke", nil)
	contains(t, c.Follow(r).Body, "Token revoked.", "Revoked")
	if r := c.API("GET", "/api/v1/me", raw, nil); r.Status != 401 {
		t.Fatalf("%d", r.Status)
	}
}

// The page that shows a new token marks itself so app.js replaces the POST
// history entry with GET /admin/tokens: a refresh then reloads the list
// instead of offering to resubmit the form (VAQ-59, ruling R3).
func TestTokenCreatedPageReplacesHistory(t *testing.T) {
	c := webtest.New(t).Client()
	r := c.Post("/admin/tokens", url.Values{"name": {"ci runner"}})
	contains(t, r.Body, `data-replace-url="/admin/tokens"`)
	if strings.Contains(c.Get("/admin/tokens").Body, "data-replace-url") {
		t.Fatal("the list page marks itself too")
	}
}

// VAQ-212: Revoke asks first, with its own words for the local token.
func TestTokenRevokeAsksFirst(t *testing.T) {
	e := webtest.New(t)
	c := e.Client()
	c.Post("/admin/tokens", url.Values{"name": {"ci runner"}})
	c.Post("/admin/tokens", url.Values{"name": {"local"}})
	body := html.UnescapeString(c.Get("/admin/tokens").Body)
	contains(t, body,
		`data-confirm="Revoke ci runner? Anything using it stops working."`,
		`data-confirm="Revoke local? The CLI gets a new token the next time it starts the server."`)
}

// AA-R16: the overview lists VQ_DATA_DIR and every setting Vaquero reads,
// the value in effect (defaults included, secrets redacted) and where it
// came from, then vaquero.env's path and warnings under the table.
func TestOverviewEverySetting(t *testing.T) {
	e := webtest.New(t)
	c := e.Client()
	page := c.Get("/admin").Body
	i := strings.Index(page, `id="settings"`)
	if i < 0 {
		t.Fatal("no settings section")
	}
	sec := page[i : i+strings.Index(page[i:], "</section>")]
	for _, k := range append([]string{"VQ_DATA_DIR"}, config.Known...) {
		if !strings.Contains(sec, ">"+k+"<") {
			t.Errorf("no row for %s", k)
		}
	}
	row := func(key string) string {
		j := strings.Index(sec, ">"+key+"<")
		if j < 0 {
			t.Fatalf("no row %s", key)
		}
		return sec[j : j+strings.Index(sec[j:], "</tr>")]
	}
	contains(t, row("VQ_ADDR"), "127.0.0.1:7878", "default")
	contains(t, row("VQ_DATA_DIR"), e.Deps.Cfg.DataDir, "environment")
	contains(t, row("VQ_LOG_LEVEL"), "info")
	contains(t, row("VQ_BLOB_STORE"), "sqlite")
	contains(t, row("VQ_S3_REGION"), "auto")
	contains(t, row("VQ_S3_ENDPOINT"), "—")

	// Secrets set in the environment and in vaquero.env never show whole.
	for _, where := range []string{"environment", "file"} {
		dir := t.TempDir()
		env := map[string]string{"VQ_DATA_DIR": dir}
		pairs := map[string]string{"VQ_BLOB_STORE": "s3", "VQ_S3_ENDPOINT": "s3.example.test:9000", "VQ_S3_BUCKET": "vq",
			"VQ_S3_ACCESS_KEY_ID": configtest.AccessKeyID, "VQ_S3_SECRET_ACCESS_KEY": configtest.Secret}
		if where == "environment" {
			maps.Copy(env, pairs)
		} else {
			text := ""
			for k, v := range pairs {
				text += k + "=\"" + v + "\"\n"
			}
			text += "VQ_FUTURE_THING=1\n"
			if err := os.WriteFile(config.EnvFilePath(dir), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cfg, err := config.FromEnv(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		e.Deps.Cfg = cfg
		e.Rebuild()
		page = c.Get("/admin").Body
		configtest.NoLeak(t, "/admin from "+where, page)
		contains(t, page, config.Redact("VQ_S3_SECRET_ACCESS_KEY", configtest.Secret), config.Redact("VQ_S3_ACCESS_KEY_ID", configtest.AccessKeyID))
		if where == "file" {
			contains(t, page, "vaquero.env", "VQ_FUTURE_THING", config.EnvFilePath(dir))
			// The warnings and the file's path sit under the table.
			if strings.Index(page, "data-env-warnings") < strings.Index(page, `id="settings"`) ||
				strings.Index(page, "data-env-warnings") > strings.Index(page, `id="storage"`) {
				t.Fatal("warnings are not under the settings table")
			}
		}
	}
}

// A credentialed VQ_S3_ENDPOINT left in the environment or vaquero.env is
// never shown, whatever backend is in use (config refuses it only for s3).
func TestOverviewEndpointUserinfoNeverShows(t *testing.T) {
	e := webtest.New(t)
	c := e.Client()
	bad := "https://" + configtest.AccessKeyID + ":" + configtest.Secret + "@s3.example.test:9000"
	for _, backend := range []string{"sqlite", "dir"} {
		for _, where := range []string{"environment", "file"} {
			dir := t.TempDir()
			env := map[string]string{"VQ_DATA_DIR": dir}
			pairs := map[string]string{"VQ_BLOB_STORE": backend, "VQ_S3_ENDPOINT": bad, "VQ_S3_REGION": "eu-west-1"}
			if where == "environment" {
				maps.Copy(env, pairs)
			} else {
				text := ""
				for k, v := range pairs {
					text += k + "=\"" + v + "\"\n"
				}
				if err := os.WriteFile(config.EnvFilePath(dir), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.FromEnv(func(k string) string { return env[k] })
			if err != nil {
				t.Fatal(err)
			}
			e.Deps.Cfg = cfg
			e.Rebuild()
			page := c.Get("/admin").Body
			configtest.NoLeak(t, "/admin "+backend+" "+where, page)
			contains(t, page, "eu-west-1")
		}
	}
}
