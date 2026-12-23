package api

// Qué comprobaciones de la instalación avisan y a quién: GET /api/v1/instance/alerts y PUT y DELETE …/alerts/{key}, lo
// mismo que «jighub admin alertas» (internal/salud/preferencias.go). Solo para la persona que la administra.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/salud"
)

// alertSettings es la parte de la vigilancia que guarda los avisos elegidos (*salud.Vigia).
type alertSettings interface {
	Canales() []string
	Avisos(ctx context.Context) ([]salud.Aviso, error)
	CambiarAviso(ctx context.Context, clave string, c salud.Cambio, by *uuid.UUID) (salud.Aviso, error)
	QuitarAviso(ctx context.Context, clave string) error
}

func (a *API) registerInstanceAlerts() {
	a.handle("GET /api/v1/instance/alerts", a.need(a.instanceAlerts))
	a.handle("PUT /api/v1/instance/alerts/{key}", a.need(a.instanceAlertPut))
	a.handle("DELETE /api/v1/instance/alerts/{key}", a.need(a.instanceAlertDelete))
}

type instanceAlertJSON struct {
	Key        string     `json:"key"`
	Name       string     `json:"name"`
	Email      bool       `json:"email"`
	Webhook    bool       `json:"webhook"`
	Recipients []string   `json:"recipients"` // vacío: todos los que administran
	MutedUntil *time.Time `json:"muted_until,omitempty"`
}

type instanceAlertsJSON struct {
	Channels []string            `json:"channels"`
	Alerts   []instanceAlertJSON `json:"alerts"`
}

type instanceAlertIn struct {
	Email      *bool     `json:"email,omitempty"`
	Webhook    *bool     `json:"webhook,omitempty"`
	Recipients *[]string `json:"recipients,omitempty"`
	MuteHours  *int      `json:"mute_hours,omitempty"`
}

// alertsReady pasa a quien administra la instalación; para escribir, además con un token que no sea solo de lectura.
func (a *API) alertsReady(w http.ResponseWriter, r *http.Request, c caller, write bool) (alertSettings, bool) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "alerts")
		return nil, false
	}
	s, can := a.health.(alertSettings)
	if !can {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no vigila su estado.")
		return nil, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return s, true
}

func (a *API) writeInstanceAlerts(w http.ResponseWriter, r *http.Request, s alertSettings) {
	list, err := s.Avisos(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudieron leer los avisos.")
		return
	}
	out := instanceAlertsJSON{Channels: append([]string{}, s.Canales()...), Alerts: []instanceAlertJSON{}}
	for _, x := range list {
		out.Alerts = append(out.Alerts, instanceAlertJSON{Key: x.Clave, Name: x.Nombre, Email: x.Correo, Webhook: x.Webhook,
			Recipients: x.Para, MutedUntil: x.Hasta})
	}
	ok(w, out)
}

func (a *API) instanceAlerts(w http.ResponseWriter, r *http.Request, c caller) {
	if s, ready := a.alertsReady(w, r, c, false); ready {
		a.writeInstanceAlerts(w, r, s)
	}
}

func (a *API) instanceAlertPut(w http.ResponseWriter, r *http.Request, c caller) {
	s, ready := a.alertsReady(w, r, c, true)
	if !ready {
		return
	}
	var in instanceAlertIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.Email == nil && in.Webhook == nil && in.Recipients == nil && in.MuteHours == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di qué cambiar: `email`, `webhook`, `recipients` o `mute_hours`.")
		return
	}
	by := c.actor.ID
	_, err := s.CambiarAviso(r.Context(), r.PathValue("key"), salud.Cambio{Correo: in.Email, Webhook: in.Webhook, Para: in.Recipients, Horas: in.MuteHours}, &by)
	if failAlert(w, err) {
		return
	}
	a.logInstanceAlert(r, c, in)
	a.writeInstanceAlerts(w, r, s)
}

func (a *API) instanceAlertDelete(w http.ResponseWriter, r *http.Request, c caller) {
	s, ready := a.alertsReady(w, r, c, true)
	if !ready || failAlert(w, s.QuitarAviso(r.Context(), r.PathValue("key"))) {
		return
	}
	a.logInstanceAlert(r, c, instanceAlertIn{})
	a.writeInstanceAlerts(w, r, s)
}

// failAlert contesta el error de un cambio; false si no lo hubo.
func failAlert(w http.ResponseWriter, err error) bool {
	var bad salud.ErrPreferencia
	switch {
	case err == nil:
		return false
	case errors.Is(err, salud.ErrComprobacion):
		fail(w, http.StatusNotFound, "not_found", "No hay una comprobación con esa clave. Son: "+salud.Claves()+".")
	case errors.As(err, &bad):
		fail(w, http.StatusUnprocessableEntity, "invalid", bad.Error())
	default:
		fail(w, http.StatusInternalServerError, "internal", "No se pudo cambiar el aviso.")
	}
	return true
}

func (a *API) logInstanceAlert(r *http.Request, c caller, in instanceAlertIn) {
	detail := map[string]any{"comprobacion": r.PathValue("key"), "origen": "api"}
	if in.Email != nil {
		detail["correo"] = *in.Email
	}
	if in.Webhook != nil {
		detail["webhook"] = *in.Webhook
	}
	if in.Recipients != nil {
		detail["destinatarios"] = len(*in.Recipients)
	}
	if in.MuteHours != nil {
		detail["silencio_horas"] = *in.MuteHours
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.HealthAlertsChanged, ResourceKind: "instance", ResourceID: "avisos", IP: c.ip,
		Detail: detail}.By(c.actor))
}
