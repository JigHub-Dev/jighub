package api

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/obs"
)

// Tope por organización (modo cloud): además del tope de cada token, la suma de los tokens de los miembros de una
// organización en sus rutas (/api/v1/orgs/{org}/…, /api/v1/projects/{org}/…) tiene un máximo por minuto, para que un enjambre
// de un cliente no se coma la instalación. Las rutas que cruzan organizaciones solo llevan el tope por token, y /oauth/token
// el de 60 por minuto e IP de web.

// SetOrgLimit fija las peticiones por minuto por organización; 0 lo apaga.
func (a *API) SetOrgLimit(perMinute int) { a.orgPerMinute = perMinute }

// orgBudget descuenta la petición del cupo de la organización de la dirección. Solo cuenta a sus miembros: quien no lo es no
// puede gastarle el cupo. Si se acabó, contesta 429 y devuelve false. Las llamadas de dentro de un mensaje de /mcp la pagan una
// sola vez (OncePerOrg, interno.go).
func (a *API) orgBudget(w http.ResponseWriter, r *http.Request, c caller) bool {
	limit := a.orgLimit()
	if limit <= 0 || c.token == nil || c.actor.Admin {
		return true
	}
	slug, ok := PinnedOrg(r.URL.Path)
	if !ok || slug == "" {
		return true
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), slug)
	if err != nil {
		return true // la ruta contesta 404
	}
	if role, err := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); err != nil || role == authz.RoleNone {
		return true
	}
	var paid *orgPaid
	if _, internal := r.Context().Value(internalKey{}).(internalCaller); internal {
		paid, _ = r.Context().Value(orgPaidKey{}).(*orgPaid)
	}
	if paid != nil {
		paid.mu.Lock()
		defer paid.mu.Unlock()
		if paid.done[org.ID] {
			return true
		}
	}
	_, reset, allowed := a.lim.take("org:"+org.ID.String(), limit)
	if allowed {
		if paid != nil {
			paid.done[org.ID] = true
		}
		return true
	}
	obs.CountRateLimited(obs.LimiterAPI)
	wait := strconv.Itoa(max(int(time.Until(reset).Seconds())+1, 1))
	w.Header().Set("Retry-After", wait)
	failDetails(w, http.StatusTooManyRequests, "org_rate_limited", "Tu organización pasó su límite de "+strconv.Itoa(limit)+" peticiones por minuto entre todos sus tokens. Ese tope lo puede subir la administración de esta instalación. Espera "+wait+" s.",
		rateOf("organization", limit, reset, atoi(wait)))
	return false
}
