package api

// GET /api/v1/rate_limit: cuánto queda del cupo de quien llama y cuándo se repone. Mira los cubos sin descontar: preguntar no
// gasta (authenticate no cuenta esta ruta; un token no válido sí cuenta, como en todas). Solo sale lo de quien pregunta.

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

const rateLimitRoute = "GET /api/v1/rate_limit"

func (a *API) registerRateLimit() { a.handle(rateLimitRoute, a.any(a.rateLimits)) }

type rateWindowJSON struct {
	Limit     int   `json:"limit"` // peticiones por minuto; 0: sin tope
	Remaining int   `json:"remaining"`
	Used      int   `json:"used"`
	Reset     int64 `json:"reset"` // segundos Unix
}

type orgRateJSON struct {
	Org string `json:"org"`
	rateWindowJSON
}

type rateResourcesJSON struct {
	// Core es el cupo que antes se va a acabar: el que enseñan las cabeceras X-RateLimit-* del resto de rutas.
	Core rateWindowJSON `json:"core"`
	// Agent y OrgAgents solo salen con un agente de una organización: su parte y el cupo común.
	Agent         *rateWindowJSON `json:"agent,omitempty"`
	OrgAgents     *rateWindowJSON `json:"org_agents,omitempty"`
	Organizations []orgRateJSON   `json:"organizations,omitempty"`
}

type rateLimitJSON struct {
	Scope     string            `json:"scope"` // token | anonymous | organization_agents
	Resources rateResourcesJSON `json:"resources"`
	Rate      rateWindowJSON    `json:"rate"` // lo mismo que resources.core
}

// peek es take sin contar: lo que queda en la ventana de key. Sin ventana abierta queda todo, y se repondría dentro de una.
func (l *limiter) peek(key string, limit int) (remaining int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.m[key]
	if b == nil || !now.Before(b.reset) {
		return limit, now.Add(l.win)
	}
	return max(limit-b.count, 0), b.reset
}

func (a *API) window(key string, limit int) rateWindowJSON {
	rem, reset := a.lim.peek(key, limit)
	return rateWindowJSON{Limit: limit, Remaining: rem, Used: limit - rem, Reset: reset.Unix()}
}

// ownWindows son los cubos por minuto de quien llama, sin descontar. Los usan GET /rate_limit y el consumo (consumo.go).
func (a *API) ownWindows(c caller) (scope string, res rateResourcesJSON) {
	switch {
	case c.token == nil:
		return "anonymous", rateResourcesJSON{Core: a.window(tope.OriginKey(c.ip), a.anonLimit())}
	case !c.payerOrg:
		core := a.window(ownKey(*c.token, c.payer), a.tokenLimit())
		if all := a.window(rateKey(c.payer), a.accountLimit()); all.Remaining < core.Remaining {
			core = all
		}
		return "token", rateResourcesJSON{Core: core}
	}
	if limit := a.orgAgentsLimit(); limit > 0 {
		own := a.window("agente:"+c.token.Actor.ID.String(), max(limit/2, 1))
		all := a.window(rateKey(c.payer), limit)
		res = rateResourcesJSON{Core: all, Agent: &own, OrgAgents: &all}
		if own.Remaining == 0 || own.Remaining < all.Remaining {
			res.Core = own
		}
	}
	return "organization_agents", res
}

// rateLimits mira los mismos cubos que gastan authenticate, spend (limite_ritmo.go) y orgBudget (limite_org.go).
func (a *API) rateLimits(w http.ResponseWriter, r *http.Request, c caller) {
	out := rateLimitJSON{}
	out.Scope, out.Resources = a.ownWindows(c)
	res := &out.Resources
	if a.orgLimit() > 0 && c.token != nil && !c.actor.Admin {
		rows, err := a.d.Q.ListOrgsForUser(r.Context(), c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las organizaciones.")
			return
		}
		for _, o := range rows {
			// Sin org.read el token no sabe de sus organizaciones tampoco por aquí.
			if a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(o.ID)) {
				res.Organizations = append(res.Organizations, orgRateJSON{o.Slug, a.window("org:"+o.ID.String(), a.orgLimit())})
			}
		}
	}
	out.Rate = res.Core
	if res.Core.Limit > 0 {
		h := w.Header()
		h.Set("X-RateLimit-Limit", strconv.Itoa(res.Core.Limit))
		h.Set("X-RateLimit-Remaining", strconv.Itoa(res.Core.Remaining))
		h.Set("X-RateLimit-Reset", strconv.FormatInt(res.Core.Reset, 10))
	}
	ok(w, out)
}
