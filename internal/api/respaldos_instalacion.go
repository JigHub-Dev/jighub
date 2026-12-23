package api

// El estado de los respaldos y pedir uno por la API: /api/v1/instance/backups, lo mismo que /admin/respaldos. jighub no
// respalda: cuenta lo que dejó el proceso de respaldo y le deja el pedido. Solo para quien administra la instalación.

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const instanceBackupsPath = "/api/v1/instance/backups"

// BackupState es lo que la web lee de la carpeta de estado del respaldo.
type BackupState struct {
	Known         bool       `json:"known"`
	LastSuccess   *time.Time `json:"last_success_at,omitempty"`
	Size          string     `json:"size,omitempty"`
	Verified      bool       `json:"verified"`
	Late          bool       `json:"late"`
	Failed        bool       `json:"failed"`
	OffsiteFailed bool       `json:"offsite_failed"`
	RestoreFailed bool       `json:"restore_failed"`
	RestoreOK     *time.Time `json:"last_restore_test_at,omitempty"`
	// La última verificación del respaldo (verificar.sh); ausentes si no consta ninguna. El motivo, solo si no salió bien.
	VerifiedAt        *time.Time `json:"last_verification_at,omitempty"`
	VerificationOK    *bool      `json:"last_verification_ok,omitempty"`
	VerificationError string     `json:"last_verification_error,omitempty"`
	Notes             []string   `json:"notes"`
	// CanRequest es false si este despliegue no recoge pedidos o ya hay uno en marcha.
	CanRequest bool `json:"can_request"`
}

// BackupTools es lo que la web le presta a la API. Request es nil si este despliegue no recoge pedidos.
type BackupTools struct {
	State   func(time.Time) BackupState
	Request func() error
}

// SetBackups conecta los respaldos; sin ellos las rutas contestan 503.
func (a *API) SetBackups(t BackupTools) { a.backups = t }

func (a *API) registerInstanceBackups() {
	a.handle("GET "+instanceBackupsPath, a.need(a.instanceBackupsGet))
	a.handle("POST "+instanceBackupsPath, a.need(a.instanceBackupsAsk))
}

// instanceBackupsOperator pasa a quien administra la instalación; con false ya respondió.
func (a *API) instanceBackupsOperator(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "backups")
		return false
	}
	if a.backups.State == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no enseña sus respaldos por la API.")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func (a *API) instanceBackupsGet(w http.ResponseWriter, r *http.Request, c caller) {
	if a.instanceBackupsOperator(w, r, c, false) {
		ok(w, a.backups.State(time.Now()))
	}
}

func (a *API) instanceBackupsAsk(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceBackupsOperator(w, r, c, true) || !a.accountsReady(w) {
		return
	}
	state := a.backups.State(time.Now())
	if a.backups.Request == nil || !state.Known {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Este despliegue no recoge pedidos de respaldo: se lanza en el servidor.")
		return
	}
	if !state.CanRequest {
		fail(w, http.StatusConflict, "conflict", "Ya hay un respaldo en marcha.")
		return
	}
	if err := a.d.Accounts.AdminRequestBackup(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, a.backups.Request); err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, a.backups.State(time.Now()))
}
