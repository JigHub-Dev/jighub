package api

// Quién puede crear una cuenta: GET /api/v1/instance/registration, lo mismo que /admin/altas. Cerrar las altas está en
// altas_cambiar.go.

import (
	"context"
	"net/http"

	"jighub/internal/authz"
)

// RegistrationStatus es la respuesta.
type RegistrationStatus struct {
	Effective      string   `json:"effective"`  // open, invite o closed: lo que rige
	Configured     string   `json:"configured"` // JIGHUB_SIGNUP
	ClosedByAdmin  string   `json:"closed_by_admin,omitempty"`
	ConfigDomains  []string `json:"config_domains"`
	ConfigBlocked  []string `json:"config_blocked_domains"`
	AdminDomains   []string `json:"admin_domains"`
	AdminBlocked   []string `json:"admin_blocked_domains"`
	Accounts       int      `json:"accounts"`
	MaxAccounts    int      `json:"max_accounts"` // 0: sin tope
	SignupsLastDay int      `json:"signups_last_day"`
	SignupsPerDay  int      `json:"signups_per_day"` // 0: sin tope
}

func (a *API) registerRegistration() {
	a.handle("GET /api/v1/instance/registration", a.need(a.instanceRegistration))
	a.handle("PUT /api/v1/instance/registration", a.need(a.instanceRegistrationPut)) // altas_cambiar.go
}

// SetRegistrationStatus conecta quien lo cuenta; sin él la ruta contesta 503.
func (a *API) SetRegistrationStatus(f func(context.Context) (RegistrationStatus, error)) {
	a.registration = f
}

func (a *API) instanceRegistration(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "registration")
		return
	}
	if a.registration == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no enseña sus altas por la API.")
		return
	}
	out, err := a.registration(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer quién puede crear cuentas.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
