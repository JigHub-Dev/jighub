package api

// Qué cambió en el tronco principal desde la última visita (internal/visitas/tronco.go): para ponerse al día sin leer la
// historia entera. La marca es la misma que mueve la web al abrir el Tronco.

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/visitas"
)

const trunkVisitRoute = "/api/v1/projects/{org}/{project}/trunk/visit"

// trunkVisitMax es cuántos cambios nuevos se detallan.
const trunkVisitMax = 50

type trunkVisitJSON struct {
	// LastSeenAt es la última visita; no viene si nunca hubo una.
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	NewChanges int        `json:"new_changes"`
	// More: hay más de los que se miran; new_changes cuenta solo los últimos.
	More bool `json:"more"`
	// CompareURL es el diff de todo lo nuevo junto; no viene si no hay nada.
	CompareURL string       `json:"compare_url,omitempty"`
	Changes    []changeJSON `json:"changes"` // los nuevos, del más reciente al más antiguo, hasta 50
}

func (a *API) trunkVisitGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	got, err := visitas.New(a.d.Q).PeekTrunk(r.Context(), p.ID, c.actor.ID, c.actor.Handle)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo nuevo del tronco.")
		return
	}
	base := a.base(org, p)
	out := trunkVisitJSON{NewChanges: len(got.Rows), More: got.More, Changes: []changeJSON{}}
	if !got.Since.IsZero() {
		out.LastSeenAt = &got.Since
	}
	if n := len(got.Rows); n > 0 {
		out.CompareURL = base + "/comparar/@" + strconv.FormatInt(got.Rows[n-1].Parent, 10) + "..@" + strconv.FormatInt(got.Rows[0].Tx, 10)
	}
	for _, rec := range got.Rows[:min(len(got.Rows), trunkVisitMax)] {
		out.Changes = append(out.Changes, a.changeView(base, rec))
	}
	a.markDeclared(r.Context(), p, out.Changes)
	a.signChanges(r.Context(), p.ID, out.Changes)
	ok(w, out)
}

func (a *API) trunkVisitMark(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectRead, p) {
		a.deny(w, r, c, authz.ProjectRead, "project", p.Slug)
		return
	}
	if err := visitas.New(a.d.Q).MarkTrunk(r.Context(), p.ID, c.actor.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo apuntar la visita.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
