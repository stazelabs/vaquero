package handlers

import (
	"errors"
	"net/http"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
)

// APIBackupSnapshot is POST /api/v1/backups/snapshot {"kind": "preimport"}
// (VAQ-343): a snapshot taken before a client's import writes anything
// (vaquero import linear --team), then pruned to appdb.BackupKeep of its
// kind, as every snapshot is. Only the kind preimport is taken, and only
// for the owner: an agent, acting through the owner's token or its own, is
// refused with 403, as for an export. It is no tracker change, so it writes
// no event, and no MCP tool reaches it. Its write deadline is
// snapshotWriteTime, as for the admin page's snapshot. The answer is 201
// {"name", "kind", "size"}; no room on the volume is 507 low_space.
func APIBackupSnapshot(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !core.IsOwner(apiActor(r)) {
			api.WriteFailure(w, api.Fail(http.StatusForbidden, "forbidden", "Only the owner can take a snapshot."))
			return
		}
		var in struct {
			Kind string `json:"kind"`
		}
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		if appdb.Kind(in.Kind) != appdb.KindPreImport {
			f := api.Fail(http.StatusUnprocessableEntity, "invalid", "The kind is preimport.")
			f.Fields = map[string]string{"kind": "The kind is preimport."}
			api.WriteFailure(w, f)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(snapshotWriteTime))
		info, err := snapshotNext(r.Context(), d.RDB, d.BackupDir, appdb.KindPreImport, d.Now())
		switch {
		case errors.Is(err, appdb.ErrLowSpace):
			api.WriteFailure(w, api.Fail(http.StatusInsufficientStorage, "low_space", "Not enough free disk space to save a snapshot."))
			return
		case err != nil:
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		if _, err := appdb.PruneBackups(d.BackupDir, appdb.BackupKeep); err != nil {
			d.Logger.WarnContext(r.Context(), "prune backups", "err", err)
		}
		api.WriteJSON(w, http.StatusCreated, api.Snapshot{Name: info.Name, Kind: string(info.Kind), Size: info.Size})
	}
}
