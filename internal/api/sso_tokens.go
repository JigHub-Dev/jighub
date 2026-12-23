package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// ssoAllows es el corte de entrada de las rutas de una organización para un token sin autorizar con SSO
// (authz/sso_tokens.go) o cerrado allí por ser de un agente que no cumple (authz/recorte_tokens.go). Se decide por la organización de la dirección y no por el proyecto: uno privado y uno que no existe
// contestan igual. Leer lo público sigue pasando: un proyecto público y, sin proyecto, lo que se sirve sin token.
func (a *API) ssoAllows(w http.ResponseWriter, r *http.Request, c caller, open bool) bool {
	slug := r.PathValue("org")
	if c.token == nil || slug == "" {
		return true
	}
	broken := func() {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar la política de la organización.")
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return true
	}
	if err != nil {
		broken()
		return false
	}
	shut, err := a.d.Authz.SSOShutsToken(r.Context(), c.actor, org.ID)
	if err != nil {
		broken()
		return false
	}
	cut, err := a.d.Authz.TokenCut(r.Context(), c.actor, org.ID)
	if err != nil {
		broken()
		return false
	}
	if !shut && !cut {
		return true
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if name := r.PathValue("project"); name != "" {
			p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: name})
			if err == nil && p.Visibility == authz.VisPublic && p.JigdDoubtMs == nil {
				return true
			}
		} else if open {
			return true
		}
	}
	if cut {
		failDetails(w, http.StatusForbidden, "agent_access_closed", "No entras: "+authz.TokenCutReason+".",
			policyDetails{Reason: "org_policy", Policy: "token_cut", Organization: org.Slug,
				How: "Lo aprueba un dueño de la organización, o se emite un token nuevo que cumpla lo que exige."})
		return false
	}
	failDetails(w, http.StatusForbidden, "sso_required", ssoNeeded(a.d.BaseURL, org.Slug),
		policyDetails{Reason: "org_policy", Policy: "sso", Organization: org.Slug, How: ssoNeeded(a.d.BaseURL, org.Slug)})
	return false
}

// ssoNeeded dice dónde se autoriza.
func ssoNeeded(base, org string) string {
	return "La organización exige inicio de sesión único (SSO) y este token no está autorizado. Autorízalo en " +
		strings.TrimRight(base, "/") + "/orgs/" + url.PathEscape(org) + "/autorizaciones." +
		" Lo autoriza el titular del token (el de un agente, quien responde por él: díselo); después vale el mismo token."
}
