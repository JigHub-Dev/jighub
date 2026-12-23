package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Resolver y reabrir un hilo de una propuesta o de un cambio @N (en la web, «Resolver»). Pide lo mismo que la web, project.comment y
// sus frenos.
// Que un agente solo cierre o reabra los hilos que abrió él lo aplica conv.SetResolved.

const (
	noSuchThread       = "No existe ese hilo en esta propuesta."
	noSuchChangeThread = "No existe ese hilo en este cambio."
)

func (a *API) propResolve(resolved bool) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		r, p, cp, good := a.editable(w, r, c)
		if !good {
			return
		}
		n, err := strconv.Atoi(r.PathValue("number"))
		if err != nil || n < 1 {
			a.failProp(w, proposals.ErrNotFound)
			return
		}
		pr, err := a.prop.Props.Get(r.Context(), p, n)
		if err != nil {
			a.failProp(w, err)
			return
		}
		a.setThread(w, r, c, p, proposals.Subject(cp, pr.Number), resolved, noSuchThread)
	}
}

func (a *API) changeThreadResolve(resolved bool) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		r, p, cp, good := a.editable(w, r, c)
		if !good {
			return
		}
		tx, good := txParam(w, r)
		if !good {
			return
		}
		a.setThread(w, r, c, p, a.landSubject(cp, tx), resolved, noSuchChangeThread)
	}
}

// setThread comprueba que {id} es un hilo de ese asunto y lo resuelve o lo reabre.
func (a *API) setThread(w http.ResponseWriter, r *http.Request, c caller, p store.Project, sub conv.Subject, resolved bool, missing string) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", missing)
		return
	}
	cm, err := a.t.Conv.Comment(r.Context(), id)
	if err != nil && !errors.Is(err, conv.ErrNotFound) {
		a.failConv(w, err)
		return
	}
	// Un hilo es su primer comentario; el borrador de una revisión ajena no existe.
	if err != nil || cm.ProjectID != p.ID || cm.SubjectKind != sub.Kind || cm.SubjectKey != sub.Key || cm.ThreadID != nil || cm.Role != "comment" || cm.PendingBy != nil {
		fail(w, http.StatusNotFound, "not_found", missing)
		return
	}
	if err := a.t.Conv.SetResolved(a.triageCtx(r, c, p), id, resolved, c.convActor()); err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
