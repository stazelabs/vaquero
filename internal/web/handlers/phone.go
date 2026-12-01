package handlers

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/stazelabs/vaquero/internal/qr"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// Open on phone (VAQ-300), hosted mode only: the top bar's button opens a
// dialog whose body is GET /phone?path=, the page's public address
// (VQ_PUBLIC_URL plus the path and query app.js sends) as a code and as
// text; the code is GET /qr.png?path=. Local mode mounts neither: a phone
// can't reach 127.0.0.1. Both sit behind the sign-in gate, refuse a path
// that isn't local (isLocalPath) and answer no-store. The code carries the
// address only, never a sign-in: the phone signs in once (VAQ-329 is the
// one-time link).

// qrPixels is about how many pixels a side the PNG has: the dialog draws
// it at 256 CSS pixels, so a 2x screen shows every pixel and the modules
// stay sharp.
const qrPixels = 512

// phoneAddress is the public address for the request's path parameter, or
// false when the path isn't local.
func phoneAddress(d Deps, r *http.Request) (string, bool) {
	p := r.URL.Query().Get("path")
	if !isLocalPath(p) || d.Cfg.PublicURL == nil {
		return "", false
	}
	return d.Cfg.PublicURL.String() + p, true
}

// PhoneCode is GET /phone?path=: the dialog's body, the code and the
// address, or the address alone with "This page's address is too long
// for a code." past what a version 20 code holds.
func PhoneCode(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		addr, ok := phoneAddress(d, r)
		if !ok {
			http.Error(w, "Bad path.", http.StatusBadRequest)
			return
		}
		v := templates.PhoneView{Address: addr, Image: "/qr.png?path=" + url.QueryEscape(r.URL.Query().Get("path"))}
		if _, err := qr.Encode([]byte(addr)); errors.Is(err, qr.ErrTooLong) {
			v.TooLong = true
		}
		w.Header().Set("Cache-Control", "no-store")
		renderPart(w, r, d, http.StatusOK, templates.PhoneCode(v))
	}
}

// PhoneQR is GET /qr.png?path=: the address's code as a PNG, black on
// white with the quiet zone; 422 when it is too long for a code.
func PhoneQR(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		addr, ok := phoneAddress(d, r)
		if !ok {
			http.Error(w, "Bad path.", http.StatusBadRequest)
			return
		}
		c, err := qr.Encode([]byte(addr))
		if err != nil {
			http.Error(w, "This page's address is too long for a code.", http.StatusUnprocessableEntity)
			return
		}
		scale := max(1, (qrPixels+c.Size+2*qr.QuietZone-1)/(c.Size+2*qr.QuietZone))
		b := c.PNG(scale)
		h := w.Header()
		h.Set("Content-Type", "image/png")
		h.Set("Content-Length", strconv.Itoa(len(b)))
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(b)
	}
}
