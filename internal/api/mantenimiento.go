package api

// Mantenimiento de la instalación (solo lectura): GET, PUT y DELETE /api/v1/instance/maintenance, lo mismo que «jighub admin
// mantenimiento». PUT y DELETE se atienden también durante él (internal/mantenimiento, Exempt).

import (
	"context"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
)

// MaintenanceSwitch es el interruptor del mantenimiento (internal/mantenimiento.Switch).
type MaintenanceSwitch interface {
	Read(ctx context.Context) (message string, on bool, err error)
	Enable(ctx context.Context, message string) (string, error)
	Disable(ctx context.Context) (bool, error)
}

func (a *API) registerMaintenance() {
	a.handle("GET /api/v1/instance/maintenance", a.need(a.maintenanceGet))
	a.handle("PUT /api/v1/instance/maintenance", a.need(a.maintenancePut))
	a.handle("DELETE /api/v1/instance/maintenance", a.need(a.maintenanceDelete))
}

// SetMaintenance conecta el interruptor; sin él las rutas contestan 503.
func (a *API) SetMaintenance(m MaintenanceSwitch) { a.maintenance = m }

type maintenanceJSON struct {
	On      bool   `json:"on"`
	Message string `json:"message,omitempty"`
}

type maintenanceIn struct {
	Message string `json:"message,omitempty"`
}

// maintenanceReady pasa a quien administra la instalación; para escribir, además con un token que no sea solo de lectura.
func (a *API) maintenanceReady(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "maintenance")
		return false
	}
	if a.maintenance == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no maneja su mantenimiento por la API.")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func (a *API) maintenanceGet(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.maintenanceReady(w, r, c, false) {
		return
	}
	message, on, err := a.maintenance.Read(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer el mantenimiento.")
		return
	}
	if !on {
		message = ""
	}
	ok(w, maintenanceJSON{On: on, Message: message})
}

func (a *API) maintenancePut(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.maintenanceReady(w, r, c, true) {
		return
	}
	var in maintenanceIn
	if !readStrict(w, r, &in) {
		return
	}
	message, err := a.maintenance.Enable(r.Context(), in.Message)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo activar el mantenimiento.")
		return
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.MaintenanceOn, ResourceKind: "instance", ResourceID: "mantenimiento", IP: c.ip,
		Detail: map[string]any{"origen": "api"}}.By(c.actor))
	ok(w, maintenanceJSON{On: true, Message: message})
}

func (a *API) maintenanceDelete(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.maintenanceReady(w, r, c, true) {
		return
	}
	was, err := a.maintenance.Disable(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo quitar el mantenimiento.")
		return
	}
	if was {
		a.au.Log(r.Context(), audit.Event{Action: audit.MaintenanceOff, ResourceKind: "instance", ResourceID: "mantenimiento", IP: c.ip,
			Detail: map[string]any{"origen": "api"}}.By(c.actor))
	}
	ok(w, maintenanceJSON{})
}
