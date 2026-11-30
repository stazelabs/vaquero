package handlers

import (
	"crypto/subtle"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/apitoken"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/middleware"
)

// APIPasswordSet is PUT /api/v1/me/password (VAQ-267, AE-R2, AE-R7):
// {"password"} sets the owner's password and answers 204. Only the local
// token, the one whose hash matches {data dir}/token, may call it: a token
// minted on the Admin page, an agent (Vaquero-Agent) and an MCP call are
// refused with core.PasswordRule as 422, and so is a request when the file
// can't be read. The body is never logged.
func APIPasswordSet(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Password string `json:"password"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		if !isLocalToken(d, r) {
			f := api.FromCore(&core.Invalid{Fields: map[string]string{"password": core.PasswordRule}}, nil)
			apiFail(w, r, d, f, nil)
			return
		}
		if err := d.Core.SetPassword(r.Context(), apiActor(r).ID, in.Password); err != nil {
			apiFail(w, r, d, api.FromCore(err, func(*core.Conflict) any { return nil }), err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// isLocalToken reports whether the request's token is the one in the data
// directory's token file. The file is read on every call (it is rare), and
// one that can't be read, or a request with no token, is a no.
func isLocalToken(d Deps, r *http.Request) bool {
	got := middleware.APITokenHash(r.Context())
	if got == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(d.Cfg.DataDir, "token"))
	if err != nil {
		return false
	}
	raw := strings.TrimSpace(string(b))
	if raw == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(apitoken.Hash(raw))) == 1
}
