package handlers_test

import (
	"bytes"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-300: in hosted mode the top bar has Open on phone, and its dialog's
// body is the page's public address as a code and as text.
func TestOpenOnPhone(t *testing.T) {
	e := webtest.NewHosted(t, "https://vq.example.com")
	c := e.Client()
	e.SignIn(c)

	home := c.Get("/")
	for _, want := range []string{"data-phone-open", `id="vq-phone"`, `aria-label="Open on phone"`} {
		if !strings.Contains(home.Body, want) {
			t.Errorf("the page has no %s", want)
		}
	}

	path := "/p/VAQ/list?status=todo&q=a b"
	r := c.Get("/phone?path=" + url.QueryEscape(path))
	if r.Status != 200 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("/phone: %d %q", r.Status, r.Header.Get("Cache-Control"))
	}
	if !strings.Contains(r.Body, "https://vq.example.com/p/VAQ/list?status=todo&amp;q=a b") {
		t.Fatalf("no address: %s", r.Body)
	}
	img := `src="/qr.png?path=` + strings.ReplaceAll(url.QueryEscape(path), "&", "&amp;") + `"`
	if !strings.Contains(r.Body, img) {
		t.Fatalf("no image %s: %s", img, r.Body)
	}

	q := c.Get("/qr.png?path=" + url.QueryEscape(path))
	if q.Status != 200 || q.Header.Get("Content-Type") != "image/png" || q.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("/qr.png: %d %v", q.Status, q.Header)
	}
	m, err := png.Decode(bytes.NewReader([]byte(q.Body)))
	if err != nil {
		t.Fatal(err)
	}
	if side := m.Bounds().Dx(); side < 500 || side > 700 || m.Bounds().Dy() != side {
		t.Fatalf("PNG is %v", m.Bounds())
	}
}

// An address past what a code holds shows the sentence and the address;
// its image route refuses.
func TestOpenOnPhoneTooLong(t *testing.T) {
	e := webtest.NewHosted(t, "https://vq.example.com")
	c := e.Client()
	e.SignIn(c)
	path := "/search?q=" + strings.Repeat("a", 700)
	r := c.Get("/phone?path=" + url.QueryEscape(path))
	if r.Status != 200 || !strings.Contains(r.Body, "This page's address is too long for a code.") || strings.Contains(r.Body, "<img") {
		t.Fatalf("/phone: %d %s", r.Status, r.Body)
	}
	if !strings.Contains(r.Body, "https://vq.example.com"+path) {
		t.Fatal("no address")
	}
	if q := c.Get("/qr.png?path=" + url.QueryEscape(path)); q.Status != http.StatusUnprocessableEntity {
		t.Fatalf("/qr.png: %d", q.Status)
	}
}

// A path that isn't local (another host, a scheme, a backslash, a control
// character, empty) is refused by both routes.
func TestOpenOnPhoneRefusesForeignPaths(t *testing.T) {
	e := webtest.NewHosted(t, "https://vq.example.com")
	c := e.Client()
	e.SignIn(c)
	for _, p := range []string{"", "https://evil.example/", "//evil.example/", `/\evil.example`, "p/VAQ", "/a\nb", "/a\x7f"} {
		for _, route := range []string{"/phone", "/qr.png"} {
			if r := c.Get(route + "?path=" + url.QueryEscape(p)); r.Status != http.StatusBadRequest {
				t.Errorf("%s %q: %d", route, p, r.Status)
			}
		}
	}
}

// Signed out, both routes go to the sign-in page (TestEveryWebRouteNeedsSignIn
// walks them too).
func TestOpenOnPhoneNeedsSignIn(t *testing.T) {
	e := webtest.NewHosted(t, "https://vq.example.com")
	c := e.Client()
	for _, p := range []string{"/phone?path=%2F", "/qr.png?path=%2F"} {
		if r := c.Get(p); r.Status != http.StatusSeeOther || !strings.HasPrefix(r.Location, "/signin") {
			t.Errorf("%s: %d %q", p, r.Status, r.Location)
		}
	}
}

// Local mode has no button, no dialog and no routes: a phone can't reach
// 127.0.0.1.
func TestOpenOnPhoneAbsentLocally(t *testing.T) {
	c := webtest.New(t).Client()
	if r := c.Get("/"); strings.Contains(r.Body, "data-phone-open") || strings.Contains(r.Body, "vq-phone") {
		t.Fatal("local mode shows Open on phone")
	}
	for _, p := range []string{"/phone?path=%2F", "/qr.png?path=%2F"} {
		if r := c.Get(p); r.Status != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Status)
		}
	}
}
