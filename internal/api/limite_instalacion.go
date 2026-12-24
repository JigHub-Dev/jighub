package api

// Los límites de peticiones de la instalación: GET /api/v1/instance/limits y PUT y DELETE …/limits/{key}, lo mismo que
// «jighub admin limites» (internal/ritmo). Solo para la persona que la administra. Lo puesto rige sin reiniciar.

import (
	"errors"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/ritmo"
)

func (a *API) registerInstanceLimits() {
	a.handle("GET /api/v1/instance/limits", a.need(a.instanceLimits))
	a.handle("PUT /api/v1/instance/limits/{key}", a.need(a.instanceLimitPut))
	a.handle("DELETE /api/v1/instance/limits/{key}", a.need(a.instanceLimitDelete))
}

// SetLimits conecta los límites que cambia la administración; sin ellos rige la configuración y las rutas contestan 503.
func (a *API) SetLimits(l *ritmo.Live) { a.limits = l }

// Los límites que rigen ahora: lo que puso la administración o, si no, la configuración.
func (a *API) tokenLimit() int     { return a.limits.Value(ritmo.Token, a.d.TokenPerMinute) }
func (a *API) accountLimit() int   { return a.limits.Value(ritmo.Account, a.d.AccountPerMinute) }
func (a *API) anonLimit() int      { return a.limits.Value(ritmo.Anonymous, a.d.AnonPerMinute) }
func (a *API) orgAgentsLimit() int { return a.limits.Value(ritmo.OrgAgents, a.orgAgentsPerMinute) }
func (a *API) orgLimit() int       { return a.limits.Value(ritmo.Org, a.orgPerMinute) }
func (a *API) mcpLimit() int       { return a.limits.Value(ritmo.MCP, 0) }

type instanceLimitJSON struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	PerMinute   int    `json:"per_minute"` // lo que rige; 0: sin tope
	Configured  int    `json:"configured"`
	Override    *int   `json:"override,omitempty"` // lo puesto por la administración
	Min         int    `json:"min"`
	CanDisable  bool   `json:"can_disable"` // admite 0
}

type instanceLimitsJSON struct {
	Limits []instanceLimitJSON `json:"limits"`
}

type instanceLimitIn struct {
	PerMinute *int `json:"per_minute"`
}

// limitsReady pasa a quien administra la instalación; para escribir, además con un token que no sea solo de lectura.
func (a *API) limitsReady(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "limits")
		return false
	}
	if a.limits == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no maneja sus límites por la API.")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func (a *API) writeInstanceLimits(w http.ResponseWriter, r *http.Request) {
	overrides, err := a.limits.Overrides(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudieron leer los límites.")
		return
	}
	configured := ritmo.Configured(a.d.TokenPerMinute, a.d.AnonPerMinute, a.orgAgentsPerMinute, a.orgPerMinute)
	configured[ritmo.Account] = a.d.AccountPerMinute
	out := instanceLimitsJSON{Limits: []instanceLimitJSON{}}
	for _, s := range ritmo.Statuses(configured, overrides) {
		out.Limits = append(out.Limits, instanceLimitJSON{Key: s.Key, Description: s.What, PerMinute: s.Effective, Configured: s.Configured,
			Override: s.Override, Min: s.Min, CanDisable: s.Off})
	}
	ok(w, out)
}

func (a *API) instanceLimits(w http.ResponseWriter, r *http.Request, c caller) {
	if a.limitsReady(w, r, c, false) {
		a.writeInstanceLimits(w, r)
	}
}

func (a *API) instanceLimitPut(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.limitsReady(w, r, c, true) {
		return
	}
	var in instanceLimitIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.PerMinute == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `per_minute`; para volver a la configuración usa DELETE.")
		return
	}
	a.changeInstanceLimit(w, r, c, in.PerMinute)
}

func (a *API) instanceLimitDelete(w http.ResponseWriter, r *http.Request, c caller) {
	if a.limitsReady(w, r, c, true) {
		a.changeInstanceLimit(w, r, c, nil)
	}
}

// changeInstanceLimit pone (n no nil) o quita el límite de la dirección, lo anota y contesta con todos.
func (a *API) changeInstanceLimit(w http.ResponseWriter, r *http.Request, c caller, n *int) {
	l, found := ritmo.Find(r.PathValue("key"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No hay un límite con esa clave. Son: "+ritmo.Keys()+".")
		return
	}
	if n != nil {
		if err := l.Check(*n); err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
	}
	by := c.actor.ID
	if err := a.limits.Put(r.Context(), l.Key, n, &by); err != nil && !errors.Is(err, ritmo.ErrUnknown) {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo cambiar el límite.")
		return
	}
	detail := map[string]any{"limite": l.Key, "origen": "api"}
	if n != nil {
		detail["por_minuto"] = *n
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.RateLimitsChanged, ResourceKind: "instance", ResourceID: "limites", IP: c.ip,
		Detail: detail}.By(c.actor))
	a.writeInstanceLimits(w, r)
}
