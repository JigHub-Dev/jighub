package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/boards"
	"jighub/internal/papelera"
)

// La papelera de un tablero: lo que un agente quitó (tarjetas, campos, opciones, iteraciones y vistas). Verla y restaurar
// pide lo mismo que cambiar el tablero; eliminar para siempre, además, ser una persona (lo comprueba papelera.Purge).

const auditBoardPurge = "board.trash.purge"

type removedJSON struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	RemovedBy string    `json:"removed_by"`
	RemovedAt time.Time `json:"removed_at"`
}

type removedOut struct {
	Data []removedJSON `json:"data"`
	// Truncated: se llegó al tope (las 500 más recientes) y puede haber anteriores.
	Truncated bool `json:"truncated,omitempty"`
}

func toRemoved(e papelera.Entry) removedJSON {
	return removedJSON{ID: e.ID.String(), Kind: string(e.Kind), Name: e.Name, RemovedBy: e.By, RemovedAt: e.At}
}

func (a *boardAPI) removedRoutes(n string) {
	a.handle("GET "+n+"/removed", a.need(a.boardRemoved))
	a.handle("POST "+n+"/removed/{id}/restore", a.write(a.boardRemovedRestore))
	a.handle("DELETE "+n+"/removed/{id}", a.write(a.boardRemovedPurge))
}

func (a *boardAPI) failRemoved(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, papelera.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, papelera.ErrPeople):
		fail(w, http.StatusForbidden, "people_only", err.Error())
	case errors.Is(err, papelera.ErrTaken), errors.Is(err, papelera.ErrGone):
		failConflict(w, "conflict", err)
	default:
		a.failBoard(w, err)
	}
}

func (a *boardAPI) boardRemoved(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	list, err := a.Boards.Trash(r.Context(), b)
	if err != nil {
		a.failRemoved(w, err)
		return
	}
	readable := a.Access.Readable(r.Context(), c.actor)
	out := removedOut{Data: make([]removedJSON, 0, len(list)), Truncated: len(list) >= papelera.MaxList}
	for _, e := range list {
		if e.ItemProject == uuid.Nil || readable(e.ItemProject) {
			out.Data = append(out.Data, toRemoved(e))
		}
	}
	ok(w, out)
}

// removedEntry resuelve el tablero (para cambiarlo) y la entrada de la ruta. La tarjeta de un proyecto que quien pide no lee
// no existe para él.
func (a *boardAPI) removedEntry(w http.ResponseWriter, r *http.Request, c caller) (boards.Board, papelera.Entry, bool) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return b, papelera.Entry{}, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failRemoved(w, papelera.ErrNotFound)
		return b, papelera.Entry{}, false
	}
	e, err := a.Boards.TrashEntry(r.Context(), b, id)
	if err == nil && e.ItemProject != uuid.Nil && !a.Access.Readable(r.Context(), c.actor)(e.ItemProject) {
		err = papelera.ErrNotFound
	}
	if err != nil {
		a.failRemoved(w, err)
		return b, e, false
	}
	return b, e, true
}

func (a *boardAPI) boardRemovedRestore(w http.ResponseWriter, r *http.Request, c caller) {
	b, e, good := a.removedEntry(w, r, c)
	if !good {
		return
	}
	if _, err := a.Boards.RestoreTrash(r.Context(), b, e.ID); err != nil {
		a.failRemoved(w, err)
		return
	}
	ok(w, toRemoved(e))
}

func (a *boardAPI) boardRemovedPurge(w http.ResponseWriter, r *http.Request, c caller) {
	b, e, good := a.removedEntry(w, r, c)
	if !good {
		return
	}
	if err := a.Boards.PurgeTrash(r.Context(), b, c.actor, e.ID); err != nil {
		a.failRemoved(w, err)
		return
	}
	// Eliminar para siempre lo hace una persona, y `write` solo apunta lo de los agentes: se apunta aquí.
	if org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org")); err == nil {
		a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: auditBoardPurge, ResourceKind: "board", ResourceID: org.Slug + "/" + r.PathValue("number"), IP: c.ip,
			Detail: map[string]any{"tipo": string(e.Kind), "nombre": e.Name}}.By(c.actor))
	}
	w.WriteHeader(http.StatusNoContent)
}
