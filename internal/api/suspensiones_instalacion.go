package api

// Suspender una cuenta y levantar la suspensión por la API: /api/v1/instance/accounts/{handle}/suspend y …/unsuspend, lo mismo
// que la web (internal/accounts/suspension.go). Solo para quien administra la instalación.

import (
	"context"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
)

const (
	instanceSuspendPath   = "/api/v1/instance/accounts/{handle}/suspend"
	instanceUnsuspendPath = "/api/v1/instance/accounts/{handle}/unsuspend"
)

type instanceSuspendIn struct {
	Reason string `json:"reason"`
}

type instanceSuspensionJSON struct {
	Handle    string `json:"handle"`
	Suspended bool   `json:"suspended"`
}

func (a *API) registerInstanceSuspensions() {
	a.handle("POST "+instanceSuspendPath, a.need(a.instanceSuspend))
	a.handle("POST "+instanceUnsuspendPath, a.need(a.instanceUnsuspend))
}

// instanceSuspender pasa a quien administra la instalación y devuelve con quién se llama a accounts; con false ya respondió.
// Va sin el token, como la sesión web: suspender cambia la visibilidad de proyectos ajenos y esos permisos no se marcan en
// un token. El token queda apuntado en la anotación que se hace al terminar.
func (a *API) instanceSuspender(w http.ResponseWriter, r *http.Request, c caller) (accounts.Caller, bool) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "suspensions")
		return accounts.Caller{}, false
	}
	actor := c.actor
	actor.Token = nil
	return accounts.Caller{Actor: actor, IP: c.ip}, a.accountsReady(w)
}

func (a *API) instanceSuspend(w http.ResponseWriter, r *http.Request, c caller) {
	who, allowed := a.instanceSuspender(w, r, c)
	if !allowed {
		return
	}
	var in instanceSuspendIn
	if !readStrict(w, r, &in) {
		return
	}
	// Cortar la conexión no deja la suspensión a medias.
	u, err := a.d.Accounts.Suspend(context.WithoutCancel(r.Context()), who, r.PathValue("handle"), in.Reason)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{Action: audit.UserSuspended, ResourceKind: "user", ResourceID: u.Handle,
		IP: c.ip, Detail: map[string]any{"origen": "api"}}.By(c.actor))
	ok(w, instanceSuspensionJSON{Handle: u.Handle, Suspended: true})
}

func (a *API) instanceUnsuspend(w http.ResponseWriter, r *http.Request, c caller) {
	who, allowed := a.instanceSuspender(w, r, c)
	if !allowed {
		return
	}
	u, err := a.d.Accounts.Unsuspend(context.WithoutCancel(r.Context()), who, r.PathValue("handle"))
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{Action: audit.UserEnabled, ResourceKind: "user", ResourceID: u.Handle,
		IP: c.ip, Detail: map[string]any{"origen": "api", "suspension": "levantada"}}.By(c.actor))
	ok(w, instanceSuspensionJSON{Handle: u.Handle})
}
