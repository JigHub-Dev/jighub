package api

// Lo que cambiaría un cambio retenido, para leerlo antes de que alguien lo decida (internal/approvals.ReadHeld, lo mismo que
// enseña la web). Leer no decide nada: aprobar y rechazar siguen siendo de una persona que no sea parte.

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type heldFileJSON struct {
	Path       string `json:"path"`
	OldPath    string `json:"old_path,omitempty"`
	Op         string `json:"op"`
	Added      int    `json:"added"`
	Removed    int    `json:"removed"`
	Binary     bool   `json:"binary,omitempty"`
	Similarity int    `json:"similarity,omitempty"`
	Note       string `json:"note,omitempty"` // por qué no hay texto
	Diff       string `json:"diff,omitempty"`
}

type heldDiffJSON struct {
	Trunk       string         `json:"trunk,omitempty"`
	ID          string         `json:"id"`
	State       string         `json:"state"`
	Agent       string         `json:"agent"`
	Task        string         `json:"task,omitempty"`
	Motive      string         `json:"motive"`
	Zones       []string       `json:"zones"`
	Why         []string       `json:"why"`
	BaseTx      uint64         `json:"base_tx"`
	Supported   bool           `json:"supported"` // false: el jigd no da el contenido
	Added       int            `json:"added"`
	Removed     int            `json:"removed"`
	HiddenFiles int            `json:"hidden_files"`
	Files       []heldFileJSON `json:"files"`
}

// zoneMember: las aprobaciones de zona son de los miembros aunque el proyecto sea público (COMUNIDAD §7), como en la web. Si no
// lo es, deja escrita la respuesta.
func (a *API) zoneMember(w http.ResponseWriter, r *http.Request, c caller, p store.Project) bool {
	if a.member(r.Context(), c, p) {
		return true
	}
	if c.actor.IsAnonymous() {
		w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
		fail(w, http.StatusUnauthorized, "unauthorized", "Las aprobaciones de zona no son públicas: usa un token.")
		return false
	}
	a.membersOnly(w, c, "Las aprobaciones de zona son de los miembros del proyecto.")
	return false
}

func (a *API) approvalDiff(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.zoneMember(w, r, c, p) {
		return
	}
	path, good := cleanPath(r.URL.Query().Get("path"))
	if !good {
		fail(w, http.StatusUnprocessableEntity, "invalid", msgBadPath)
		return
	}
	trunk := strings.TrimSpace(r.URL.Query().Get("trunk"))
	if trunk == jigd.Principal {
		trunk = ""
	}
	id := r.PathValue("id")
	held, err := approvals.ReadHeld(jigd.WithTrunk(r.Context(), trunk), a.t.JD, p.JigdProject, id, path)
	if errors.Is(err, approvals.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa aprobación.")
		return
	} else if err != nil {
		a.failJD(w, err)
		return
	}
	x := held.Approval
	out := heldDiffJSON{Trunk: trunk, ID: id, State: x.State, Agent: x.Agent, Task: x.Task, Motive: x.Motive, Zones: append([]string{}, x.Zones()...),
		Why: append([]string{}, x.Why()...), BaseTx: x.BaseTx, Supported: held.Supported, Added: held.Added, Removed: held.Removed, HiddenFiles: held.Hidden,
		Files: make([]heldFileJSON, 0, len(held.Files))}
	for _, f := range held.Files {
		out.Files = append(out.Files, heldFileJSON{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Binary: f.Binary,
			Similarity: f.Similarity, Note: f.Note, Diff: f.Diff})
	}
	okDiff(w, out)
}

// Retirar lo propio. La regla está en internal/approvals (Withdraw): un agente, solo lo que él mismo dejó retenido; una persona,
// solo con su sesión en la web, así que con un token recibe 403 `not_yours`.

func (a *API) approvalWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "project", p.ID.String())
		return
	}
	svc := approvals.Service{Q: a.d.Q, Authz: a.d.Authz, JD: a.t.JD, OnDecided: a.t.OnApproval}
	trunk := strings.TrimSpace(r.URL.Query().Get("trunk"))
	if trunk == jigd.Principal {
		trunk = ""
	}
	res, err := svc.Withdraw(jigd.WithTrunk(r.Context(), trunk), c.actor, p, r.PathValue("id"), c.ip)
	switch {
	case err == nil:
		ok(w, decisionJSON{Trunk: trunk, ID: res.ID, State: res.State, DecidedBy: res.By, Tx: res.Tx, Already: res.Repeated})
	case errors.Is(err, approvals.ErrNotYours):
		fail(w, http.StatusForbidden, "not_yours", err.Error())
	case errors.Is(err, approvals.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe esa aprobación.")
	case errors.Is(err, approvals.ErrDecided):
		failConflict(w, "already_decided", err)
	case errors.Is(err, approvals.ErrTrunkClosed):
		failConflict(w, "conflict", err)
	default:
		a.failJD(w, err)
	}
}
