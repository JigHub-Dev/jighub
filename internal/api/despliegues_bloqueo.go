package api

// Bloquear y desbloquear un entorno (deployments/bloqueo.go).

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

type environmentLockIn struct {
	Reason string `json:"reason"`
}

type environmentLockJSON struct {
	Environment string     `json:"environment"`
	Locked      bool       `json:"locked"`
	LockedBy    string     `json:"locked_by,omitempty"`
	LockedAt    *time.Time `json:"locked_at,omitempty"`
	Reason      string     `json:"reason,omitempty"`
}

func lockView(e deployments.Environment) environmentLockJSON {
	j := environmentLockJSON{Environment: e.Name, Locked: e.Locked(), LockedBy: e.LockedBy, Reason: e.LockReason}
	if e.Locked() {
		at := e.LockedAt.UTC()
		j.LockedAt = &at
	}
	return j
}

func (a *API) envLock(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	var in environmentLockIn
	if !decodeBody(w, r, &in) {
		return
	}
	e, err := a.dep.Deployments.Lock(r.Context(), p, a.depWho(c), r.PathValue("name"), in.Reason)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectDeploy, err)
		return
	}
	ok(w, lockView(e))
}

func (a *API) envUnlock(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	e, err := a.dep.Deployments.Unlock(r.Context(), p, a.depWho(c), r.PathValue("name"))
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectDeploy, err)
		return
	}
	ok(w, lockView(e))
}
