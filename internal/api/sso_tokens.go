package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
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
	// El corte y el SSO, y lo que la ruta preguntará después de esa organización, en una ida.
	a.d.Authz.Adelantar(r.Context(), c.actor, org.ID)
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

// Las cabeceras de una lista que sale sin alguna organización de quien pide: en cuáles falta autorizar el token con SSO y
// cuáles piden un segundo factor que la cuenta no tiene.
const (
	ssoPendingHeader    = "X-Jighub-SSO-Pendiente"       // idioma: no
	strongPendingHeader = "X-Jighub-Dos-Pasos-Pendiente" // idioma: no
)

// tellPending las pone.
func tellPending(w http.ResponseWriter, sso, strong []string) {
	if len(sso) > 0 {
		w.Header().Set(ssoPendingHeader, strings.Join(sso, ","))
	}
	if len(strong) > 0 {
		w.Header().Set(strongPendingHeader, strings.Join(strong, ","))
	}
}

// slugsOf son los nombres de las organizaciones que una lista dejó fuera: casi siempre ninguna, y entonces no se lee nada.
// La que no se pueda leer no se nombra: la lista es la misma.
func (a *API) slugsOf(ctx context.Context, orgs []uuid.UUID) []string {
	var out []string
	for _, id := range orgs {
		o, err := a.d.Q.GetOrg(rls.WithOrg(ctx, id), id)
		if err != nil {
			slog.WarnContext(ctx, "api: no se supo qué le falta a la lista", "error", err) // idioma: no
			continue
		}
		out = append(out, o.Slug)
	}
	return out
}

// ssoNeeded dice dónde se autoriza.
func ssoNeeded(base, org string) string {
	return "La organización exige inicio de sesión único (SSO) y este token no está autorizado. Autorízalo en " +
		strings.TrimRight(base, "/") + "/orgs/" + url.PathEscape(org) + "/autorizaciones." +
		" Lo autoriza el titular del token (el de un agente, quien responde por él: díselo); después vale el mismo token."
}
