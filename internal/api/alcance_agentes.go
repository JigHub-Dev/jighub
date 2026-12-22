package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un agente cuyo responsable es una organización privada solo escribe dentro de ella (community.AgentReach, la única
// comprobación). Aquí la aplica `need`, la puerta de toda ruta que escribe: las rutas nuevas de un proyecto o de una organización
// quedan cubiertas sin hacer nada.

// ownTies son los vínculos propios que siempre se pueden retirar.
var ownTies = []string{"/follow", "/star", "/watch", "/subscription"}

// writesInOrg dice si la ruta (método y patrón) escribe en un proyecto o una organización.
func writesInOrg(method, pattern string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	case http.MethodDelete:
		for _, s := range ownTies {
			if strings.HasSuffix(pattern, s) {
				return false
			}
		}
	}
	return strings.Contains(pattern, "/{org}")
}

// reaches responde 403 `agent_private_org` a ese agente cuando escribe fuera. De lo que no puede leer no le dice nada: la ruta
// contesta su 404 de siempre.
func (a *API) reaches(w http.ResponseWriter, r *http.Request, c caller) bool {
	if c.actor.Kind != "agent" || a.com.Com == nil || !writesInOrg(r.Method, r.Pattern) {
		return true
	}
	ctx := r.Context()
	broken := func() bool {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el alcance del agente.")
		return false
	}
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if errors.Is(err, pgx.ErrNoRows) {
		return true
	}
	if err != nil {
		return broken()
	}
	if slug := r.PathValue("project"); slug != "" {
		p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		if errors.Is(err, pgx.ErrNoRows) {
			return true
		}
		if err != nil {
			return broken()
		}
		if !a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return true
		}
	} else if shown, err := a.com.Com.OrgShown(ctx, c.actor, org.ID); err != nil {
		return broken()
	} else if !shown {
		return true
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return broken()
	}
	if err := a.com.Com.AgentReach(ctx, u, org.ID); err != nil {
		a.au.Log(ctx, audit.Event{Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.ip,
			Detail: map[string]any{"motivo": "agent_private_org", "origen": "api"}}.By(c.actor))
		a.failCommunity(w, err)
		return false
	}
	return true
}
