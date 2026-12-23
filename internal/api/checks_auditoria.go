package api

// Lo que un agente reporta como check queda además en la auditoría, con la cuenta y el token. Los reportes de una CI o de una
// persona ya constan en el historial del check.

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/checks"
	"jighub/internal/store"
)

func (a *API) checkAudit(ctx context.Context, c caller, p store.Project, tx uint64, ck checks.Check) {
	if c.actor.IsHuman() {
		return
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: audit.CheckReported, ResourceKind: "project", ResourceID: p.ID.String(), Result: audit.OK, IP: c.ip,
		Detail: map[string]any{"project_id": p.ID.String(), "tx": tx, "name": ck.Name, "state": ck.State, "origen": "api"}}.By(c.actor))
}
