package api

// Topes de toda la instalación (internal/politica): GET y PUT /api/v1/instance/caps. Por aquí solo se endurecen; aflojarlos
// es cosa de «jighub admin topes» en el servidor.

import (
	"context"
	"errors"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/politica"
	"jighub/internal/politica/aplicar"
)

// InstanceCapsStore lee y cambia los topes de la instalación.
type InstanceCapsStore interface {
	Read(ctx context.Context) (politica.Limits, error)
	Set(ctx context.Context, change aplicar.Change, opt aplicar.Options) (aplicar.Result, error)
}

func (a *API) registerInstanceCaps() {
	a.handle("GET /api/v1/instance/caps", a.need(a.instanceCapsGet))
	a.handle("PUT /api/v1/instance/caps", a.need(a.instanceCapsPut))
}

// SetInstanceCaps conecta los topes; sin ellos las rutas contestan 503.
func (a *API) SetInstanceCaps(s InstanceCapsStore) { a.instanceCaps = s }

type instanceCapsIn struct {
	aplicar.Change
	Confirm bool `json:"confirm,omitempty"` // acepta que se cierre lo que hoy está por encima
}

type instanceCapsJSON struct {
	politica.Limits
	// Closed es lo que cerró este cambio; no viene al leer.
	Closed *aplicar.LimitImpact `json:"closed,omitempty"`
}

func (a *API) instanceCapsReady(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "caps")
		return false
	}
	if a.instanceCaps == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no maneja sus topes por la API.")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func (a *API) instanceCapsGet(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceCapsReady(w, r, c, false) {
		return
	}
	limits, err := a.instanceCaps.Read(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudieron leer los topes.")
		return
	}
	ok(w, instanceCapsJSON{Limits: limits})
}

func (a *API) instanceCapsPut(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceCapsReady(w, r, c, true) {
		return
	}
	var in instanceCapsIn
	if !readStrict(w, r, &in) {
		return
	}
	res, err := a.instanceCaps.Set(r.Context(), in.Change, aplicar.Options{Confirm: in.Confirm, Who: audit.Event{IP: c.ip}.By(c.actor)})
	var bad aplicar.Invalid
	var pending aplicar.NeedsConfirm
	switch {
	case errors.As(err, &bad):
		fail(w, http.StatusBadRequest, "invalid_request", bad.Msg)
	case errors.Is(err, aplicar.ErrLoosens):
		fail(w, http.StatusForbidden, "server_only", "Aflojar un tope de la instalación solo se hace desde el servidor («jighub admin topes»).")
	case errors.As(err, &pending):
		failDetails(w, http.StatusConflict, "confirmation_required", pending.Error()+". Si es lo que quieres, repite con `confirm`: true (en `jh`, --cerrar).", withSet(pending.Impact, "confirm", true))
	case err != nil:
		fail(w, http.StatusInternalServerError, "internal", "No se pudieron cambiar los topes.")
	default:
		ok(w, instanceCapsJSON{Limits: res.After, Closed: &res.Closed})
	}
}
