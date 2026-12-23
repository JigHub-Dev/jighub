package api

// PUT y DELETE …/changes/{tx}/format-only: apuntan @N en la lista de cambios de solo formato (blame.IgnoreFile) o lo quitan
// (internal/escritura/formato.go). Es un envío de /commits sobre la punta: mismas puertas, y sin permiso de entrar queda como
// propuesta.

import (
	"errors"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/escritura"
)

func (a *API) changeFormatOnly(on bool) func(w http.ResponseWriter, r *http.Request, c caller) {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		_, p, _, good := a.projectFor(w, r, c)
		if !good {
			return
		}
		// Antes de leer nada; commit vuelve a mirarlo todo.
		if !a.writesDirect(r.Context(), c, p) && !a.can(r.Context(), c, authz.ProjectPropose, p) {
			a.deny(w, r, c, authz.ProjectPropose, "project", p.ID.String())
			return
		}
		tx, good := txParam(w, r)
		if !good {
			return
		}
		if a.t.JD == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no puede escribir archivos por la API ahora mismo.")
			return
		}
		lr, err := a.t.JD.Log(r.Context(), p.JigdProject, 0, 0, 1)
		if err != nil {
			a.failJD(w, err)
			return
		}
		change, err := escritura.FormatList(r.Context(), a.t.JD, p.JigdProject, lr.Tip, tx, on)
		var no *escritura.Refusal
		switch {
		case errors.As(err, &no):
			fail(w, no.Status, no.Code, no.Msg)
			return
		case err != nil:
			a.failJD(w, err)
			return
		}
		a.commitBuilt(w, r, c, commitFor(lr.Tip, escritura.FormatMotive(tx, on), change))
	}
}
