package api

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/llevar"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// «Llevar al unirse» (docs/diseno/LLEVAR-AL-UNIR.md): GET, POST y DELETE …/proposals/{n}/backports.

type propBackportsIn struct {
	// Trunks son los troncos de versión a los que debe llegar la propuesta.
	Trunks []string `json:"trunks"`
}

type propInTrunkJSON struct {
	Trunk string `json:"trunk"`
	// As es el @K de ese tronco con el que llegó; BornFrom, el @N del que nació el tronco si ya lo incluía.
	As       uint64 `json:"as,omitempty"`
	BornFrom uint64 `json:"born_from,omitempty"`
}

type propBackportJSON struct {
	Trunk string `json:"trunk"`
	// State: waiting (la propuesta no ha entrado o se está llevando), done, held (espera una zona protegida) o failed.
	State string `json:"state"`
	As    uint64 `json:"as,omitempty"`
	// Reason dice por qué falló o, en una `waiting`, qué la frena (se vuelve a probar sola). Reason y RequestedBy no se dicen a quien no es miembro del proyecto.
	Reason      string    `json:"reason,omitempty"`
	RequestedBy string    `json:"requested_by,omitempty"`
	Since       time.Time `json:"since"`
}

type propBackportsOut struct {
	Proposal int `json:"proposal"`
	// MergedTx es el @N con el que entró en principal; falta si no ha entrado.
	MergedTx uint64             `json:"merged_tx,omitempty"`
	InTrunks []propInTrunkJSON  `json:"in_trunks"`
	Requests []propBackportJSON `json:"requests"`
	// Available son los troncos abiertos que todavía se pueden pedir.
	Available []string `json:"available"`
}

// Sin puerta de entrada: aquí solo se pide. Se vuelve a preguntar al llevarlo.
func (a *API) backporter() llevar.Backports {
	return llevar.Backports{Service: a.carrier(), Props: a.prop.Props}
}

func (a *API) propBackportsSend(w http.ResponseWriter, r *http.Request, c caller, p store.Project, pr proposals.Proposal) {
	view, err := a.backporter().View(r.Context(), p, pr)
	if err != nil {
		a.failBackport(w, err)
		return
	}
	member := a.member(r.Context(), c, p)
	out := propBackportsOut{Proposal: pr.Number, MergedTx: view.MergedTx, InTrunks: make([]propInTrunkJSON, 0, len(view.In)),
		Requests: make([]propBackportJSON, 0, len(view.Requests)), Available: append([]string{}, view.Available...)}
	for _, t := range view.In {
		out.InTrunks = append(out.InTrunks, propInTrunkJSON{Trunk: t.Trunk, As: t.As, BornFrom: t.BornFrom})
	}
	for _, b := range view.Requests {
		out.Requests = append(out.Requests, propBackportJSON{Trunk: b.Trunk, State: b.State, As: b.As,
			Reason: authz.MembersOnly(member, b.Reason), RequestedBy: authz.MembersOnly(member, b.By), Since: b.Since})
	}
	ok(w, out)
}

func (a *API) failBackport(w http.ResponseWriter, err error) {
	if e := llevar.Explain(err); e != nil {
		fail(w, e.Status, e.Code, e.Msg)
		return
	}
	a.failJD(w, err)
}

func (a *API) propBackportsGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, p, _, _ := a.projectFor(w, r, c)
	a.propBackportsSend(w, r, c, p, pr)
}

// propBackportTarget comprueba quién pide: lo mismo que para llevar un cambio a mano.
func (a *API) propBackportTarget(w http.ResponseWriter, r *http.Request, c caller) (store.Project, proposals.Proposal, bool) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return store.Project{}, pr, false
	}
	_, p, _, _ := a.projectFor(w, r, c)
	if !a.needLand(w, r, c, p, "proposal", strconv.Itoa(pr.Number)) {
		return p, pr, false
	}
	return p, pr, true
}

func (a *API) propBackportsPost(w http.ResponseWriter, r *http.Request, c caller) {
	p, pr, good := a.propBackportTarget(w, r, c)
	if !good || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in propBackportsIn
	if !decodeBody(w, r, &in) {
		return
	}
	if err := a.backporter().Request(audit.WithIP(r.Context(), c.ip), p, pr.Number, c.actor, nil, in.Trunks); err != nil {
		a.failBackport(w, err)
		return
	}
	a.propBackportsSend(w, r, c, p, pr)
}

func (a *API) propBackportsDelete(w http.ResponseWriter, r *http.Request, c caller) {
	p, pr, good := a.propBackportTarget(w, r, c)
	if !good {
		return
	}
	trunk := r.URL.Query().Get("trunk")
	if trunk == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Falta `trunk`: el tronco que ya no quieres.")
		return
	}
	if err := a.backporter().Cancel(audit.WithIP(r.Context(), c.ip), p, pr.Number, c.actor, nil, trunk); err != nil {
		a.failBackport(w, err)
		return
	}
	a.propBackportsSend(w, r, c, p, pr)
}
