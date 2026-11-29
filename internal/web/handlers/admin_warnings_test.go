package handlers_test

import (
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-258: vaquero.env's unknown keys, read once at boot, are listed under
// Storage, escaped.
func TestAdminHomeShowsEnvWarnings(t *testing.T) {
	e := webtest.New(t)
	e.Deps.Cfg.Warnings = []string{
		"vaquero.env sets VQ_FUTURE_THING, which Vaquero doesn't read.",
		"vaquero.env sets VQ_<b>X</b>, which Vaquero doesn't read.",
	}
	e.Rebuild()
	page := e.Client().Get("/admin").Body
	contains(t, page, `data-env-warnings`, "Found when the server started.",
		"vaquero.env sets VQ_FUTURE_THING, which Vaquero doesn&#39;t read.",
		"VQ_&lt;b&gt;X&lt;/b&gt;")
	lacks(t, page, "<b>X</b>")
}

func TestAdminHomeNoWarnings(t *testing.T) {
	e := webtest.New(t)
	page := e.Client().Get("/admin").Body
	lacks(t, page, `data-env-warnings`, "Found when the server started.")
}
