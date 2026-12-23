package api

// Cómo va la instalación: GET /api/v1/instance/health, lo mismo que las comprobaciones de /admin (internal/salud).

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/salud"
)

// HealthSource es la vigilancia de la instalación (*salud.Vigia).
type HealthSource interface {
	Mirar(ctx context.Context) []salud.Senal
	Canales() []string
}

// SetHealth conecta la vigilancia; sin ella la ruta contesta 503.
func (a *API) SetHealth(h HealthSource) { a.health = h }

type healthCheckJSON struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Remedy string `json:"remedy,omitempty"`
	// Si está, hasta entonces esa comprobación no avisa (/instance/alerts).
	MutedUntil *time.Time `json:"muted_until,omitempty"`
}

type instanceHealthJSON struct {
	OK       bool              `json:"ok"` // ninguna comprobación está mal
	Channels []string          `json:"channels"`
	Checks   []healthCheckJSON `json:"checks"`
}

// instanceHealth pide lo mismo que la web: la persona que administra la instalación. Un token recortado a unos proyectos u
// organizaciones no sirve, porque esto es de la instalación entera.
func (a *API) instanceHealth(w http.ResponseWriter, r *http.Request, c caller) {
	t := c.actor.Token
	narrowed := t != nil && (len(t.ProjectIDs) > 0 || len(t.OrgIDs) > 0 || t.PerProject != nil || t.Only != nil)
	if !c.actor.IsHuman() || !c.actor.Admin || narrowed || !a.d.Authz.Can(r.Context(), c.actor, authz.InstanceManage, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "health")
		return
	}
	if a.health == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no vigila su estado.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	out := instanceHealthJSON{OK: true, Channels: append([]string{}, a.health.Canales()...), Checks: []healthCheckJSON{}}
	for _, s := range a.health.Mirar(ctx) {
		if s.Estado == salud.Mal {
			out.OK = false
		}
		out.Checks = append(out.Checks, healthCheckJSON{Key: s.Clave, Name: s.Nombre, State: string(s.Estado), Detail: s.Detalle, Remedy: s.Remedio, MutedUntil: s.Silenciada})
	}
	ok(w, out)
}
