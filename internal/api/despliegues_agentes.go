package api

// Lo que un agente necesita además de lo que ya había (despliegues.go): pedir la vuelta atrás de un entorno, y que lo pedido
// y movido por la API quede en la auditoría con la cuenta y el token. El visto bueno y configurar entornos siguen siendo solo
// de personas.

import (
	"context"
	"encoding/json"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/store"
)

func (a *API) depAudit(ctx context.Context, c caller, p store.Project, action string, d deployments.Deployment) {
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), Result: audit.OK, IP: c.ip,
		Detail: map[string]any{"project_id": p.ID.String(), "deployment": d.ID.String(), "environment": d.Environment, "tx": d.Tx, "state": d.State, "rollback": d.Rollback, "origen": "api"}}.By(c.actor))
}

func (a *API) envRollback(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good || a.halted(w, r, c, p) {
		return
	}
	d, err := a.dep.Deployments.Rollback(r.Context(), p, a.depWho(c), r.PathValue("name"))
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectDeploy, err)
		return
	}
	a.depAudit(r.Context(), c, p, audit.DeploymentRequested, d)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.withDecision(r.Context(), p, d, a.withHold(r.Context(), p, d, a.withRetires(r.Context(), p, d, depView(a.base(org, p), d)))))
}
