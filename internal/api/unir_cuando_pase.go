package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// «Unir cuando pase» (docs/diseno/UNIR-CUANDO-PASE.md): POST y DELETE …/proposals/{n}/auto-merge.

// autoMergeJSON es la unión pedida de una propuesta mientras espera.
type autoMergeJSON struct {
	Version int `json:"version"` // la versión que se unirá
	// RequestedBy es quien la pidió; no se dice a quien no es miembro del proyecto.
	RequestedBy string    `json:"requested_by,omitempty"`
	Since       time.Time `json:"since"`
}

type autoMergeOut struct {
	Proposal propJSON   `json:"proposal"`
	Fixes    []mergeFix `json:"fixes"` // los `fixes #N` del texto; `closes` true: se cerrarán al unirse sola
	// FixesNote dice por qué algún issue de `fixes` (o de `close_fixes`) no se cerrará.
	FixesNote string `json:"fixes_note,omitempty"`
}

// autoMergeView es lo pedido sobre pr para quien llama; nil si no hay nada.
func (a *API) autoMergeView(ctx context.Context, c caller, p store.Project, pr proposals.Proposal) (*autoMergeJSON, error) {
	if pr.State != proposals.StateOpen {
		return nil, nil
	}
	auto, err := a.prop.Props.AutoMergeOf(ctx, pr)
	if err != nil || auto == nil {
		return nil, err
	}
	return &autoMergeJSON{Version: auto.Rev, RequestedBy: authz.MembersOnly(a.member(ctx, c, p), auto.Handle), Since: auto.Since}, nil
}

// propAutoMerge deja pedida la unión de la versión revisada. Recibe lo mismo que «unir» y comprueba lo mismo.
func (a *API) propAutoMerge(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", strconv.Itoa(pr.Number))
		return
	}
	var in mergeIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good {
		return
	}
	if !a.canEnter(w, r, c, p) {
		return
	}
	if in.Version <= 0 {
		fail(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` qué versión de la propuesta revisaste.")
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	fixes, err := a.mergeFixes(r.Context(), c, p, pr, u)
	if err != nil {
		a.failProp(w, err)
		return
	}
	confirmed, note := confirmFixes(fixes, in.CloseFixes)
	_, err = a.prop.Props.RequestAutoMerge(audit.WithIP(r.Context(), c.ip), p, u, pr.Number,
		proposals.AutoMergeRequest{Version: in.Version, Title: in.Title, Closes: confirmed, Actor: c.actor})
	if err != nil {
		a.failProp(w, err)
		return
	}
	out, good := a.releida(w, r, p, pr.Number, "La unión quedó pedida")
	if !good {
		return
	}
	j := a.propView(a.projectBase(org.Slug, p.Slug), out)
	auto, err := a.autoMergeView(r.Context(), c, p, out)
	falta(r.Context(), &j.Incomplete, "la unión pedida", err)
	j.AutoMerge = auto
	ok(w, autoMergeOut{Proposal: j, Fixes: fixes, FixesNote: note})
}

// propAutoMergeCancel quita lo pedido. Quién puede lo decide CancelAutoMerge.
func (a *API) propAutoMergeCancel(w http.ResponseWriter, r *http.Request, c caller) {
	j, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	if err := a.prop.Props.CancelAutoMerge(audit.WithIP(r.Context(), c.ip), p, u, pr.Number); err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, j)
}
