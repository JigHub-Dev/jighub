package api

import (
	"net/http"
	"slices"
	"time"

	"jighub/internal/authz"
	"jighub/internal/conv"
)

// Lo borrado de un proyecto (DECISIONES D25). Solo lectura y sin el texto: eliminar va solo por la web, con sesión.

type trashJSON struct {
	ID        string    `json:"id"`
	Subject   string    `json:"subject_kind"` // land | issue | proposal | discussion
	Key       string    `json:"subject_key"`
	DeletedBy string    `json:"deleted_by"`
	DeletedAt time.Time `json:"deleted_at"`
	// PurgeAt es desde cuándo se elimina; falta si esta instalación no elimina lo borrado.
	PurgeAt *time.Time `json:"purge_at,omitempty"`
	Bytes   int64      `json:"bytes"`
}

func (a *API) trashRoutes() {
	a.handle("GET /api/v1/projects/{org}/{project}/trash", a.need(a.trashList))
}

func (a *API) trashList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var items []conv.TrashItem
	if a.t.Conv != nil {
		var err error
		if items, err = a.t.Conv.Trash(r.Context(), p.ID); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo borrado.")
			return
		}
	}
	if cursor != "" {
		i := slices.IndexFunc(items, func(it conv.TrashItem) bool { return it.ID.String() == cursor })
		if i < 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor ya no vale: pide la lista desde el principio.")
			return
		}
		items = items[i+1:]
	}
	pg := Page[trashJSON]{Data: []trashJSON{}}
	for _, it := range items {
		if len(pg.Data) == limit {
			enc := encodeCursor(pg.Data[limit-1].ID)
			pg.NextCursor = &enc
			setNextLink(w, r, enc)
			break
		}
		pg.Data = append(pg.Data, trashJSON{ID: it.ID.String(), Subject: it.SubjectKind, Key: it.SubjectKey, DeletedBy: it.DeletedBy, DeletedAt: it.DeletedAt, PurgeAt: it.PurgeAt, Bytes: it.Bytes})
	}
	ok(w, pg)
}
