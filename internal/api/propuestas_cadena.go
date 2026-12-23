package api

// Propuestas encadenadas (proposals/cadena.go): `on` al crear, `on` y `chain` al leer, y quitar de la cadena.

import (
	"context"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

type chainLinkJSON struct {
	Number  int    `json:"number"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	State   string `json:"state"` // open | draft | merged | closed
}

type chainJSON struct {
	// Below son las que tiene debajo, de abajo arriba; Above, las abiertas que van encima.
	Below []chainLinkJSON `json:"below"`
	Above []chainLinkJSON `json:"above"`
	// Waiting: hay algo debajo que no ha entrado, así que esta no puede entrar.
	Waiting bool   `json:"waiting"`
	Status  string `json:"status,omitempty"` // qué le pasa con la de abajo
	// Updating: se está poniendo al día sola. Failed: por qué no se pudo.
	Updating bool   `json:"updating"`
	Failed   string `json:"failed,omitempty"`
}

// chainOf es la cadena de pr; nil si no va encima ni debajo de ninguna.
func (a *API) chainOf(ctx context.Context, p store.Project, pr proposals.Proposal) (*chainJSON, error) {
	ch, err := a.prop.Props.Chain(ctx, p, pr)
	if err != nil || len(ch.Below) == 0 && len(ch.Above) == 0 {
		return nil, err
	}
	links := func(in []proposals.Link) []chainLinkJSON {
		out := []chainLinkJSON{}
		for _, l := range in {
			out = append(out, chainLinkJSON{Number: l.Number, Version: l.Version, Title: l.Title, State: l.State})
		}
		return out
	}
	return &chainJSON{Below: links(ch.Below), Above: links(ch.Above), Waiting: ch.Waiting, Status: ch.Status, Updating: ch.Updating, Failed: ch.Failed}, nil
}

func (a *API) propUnstack(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) || !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	var in propUpdateIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectPropose); !good { // recibir el cuerpo puede tardar
		return
	}
	if !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if in.Version <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` de qué versión de la propuesta partes.", versionRequired)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	out, err := a.prop.Props.Unstack(r.Context(), p, u, pr.Number, in.Version)
	if err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, a.propView(a.projectBase(org.Slug, p.Slug), out))
}
