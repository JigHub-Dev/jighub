package api

// `GET /api/v1/orgs/{org}/export`: los datos de una organización en un JSON (internal/accounts/exportar_org.go). Pide
// `org.export` marcado en el token; el servicio mira además que la cuenta (o quien responde por el agente) sea dueña.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const orgExportRoute = "/api/v1/orgs/{org}/export"

func init() {
	docs["GET "+orgExportRoute] = opDoc{Tag: tOrgs, Summary: "Descargar los datos de la organización", Perm: authz.OrgExport, Download: "application/json",
		Query: []Param{{Name: "section", In: "query", Type: "string", Desc: "Solo esas secciones, separadas por comas (p. ej. `miembros,equipos`)."}},
		Desc: "Miembros, equipos, accesos, reglas, propiedades, etiquetas, tableros y la lista de proyectos, sin correos ni secretos. El contenido de " +
			"cada proyecto va en su exportación (`/exports`). Pide ser dueño y el permiso `org.export` marcado en el token."}
}

func (a *API) orgExportRoutes() {
	a.handle("GET "+orgExportRoute, a.need(a.orgExport))
}

// orgForExport no pide además `org.read`: a quien es de la organización y no puede se le dice qué falta; al resto, 404. Un
// token recortado a unos proyectos no se lleva lo de toda la organización.
func (a *API) orgForExport(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return org, false
	}
	if err == nil {
		if c.token != nil && !c.actor.Token.ProjectBounded(org.ID) && a.d.Authz.Can(r.Context(), c.actor, authz.OrgExport, authz.OrgRes(org.ID)) {
			return org, true
		}
		if role, rerr := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			a.deny(w, r, c, authz.OrgExport, "org", org.Slug)
			return org, false
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	return org, false
}

func (a *API) orgExport(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForExport(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	var only []string
	for _, k := range strings.Split(r.URL.Query().Get("section"), ",") {
		if k = strings.TrimSpace(k); k != "" {
			only = append(only, k)
		}
	}
	data, err := a.d.Accounts.ExportOrg(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, a.d.BaseURL, only...)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="jighub-organizacion-`+org.Slug+`.json"`)
	okDiff(w, data)
}
