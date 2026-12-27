package authz

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// AgentSees dice si la cuenta del agente puede HOY leer el proyecto y, con land, además entrar cambios en él. Es la pregunta
// por lo que sale fuera en su nombre (los webhooks de organización que creó o redirigió): no mira la petición en curso (ni su
// red ni su token), sí el tope de rol que la organización pone a sus agentes. Una cuenta que ya no existe, desactivada o en
// pausa no ve nada.
func (a *Authorizer) AgentSees(ctx context.Context, agent uuid.UUID, p store.Project, land bool) (bool, error) {
	ctx = WithoutOrigin(ctx)
	seen := false
	check := func(ctx context.Context) error {
		u, found, err := a.account(ctx, agent)
		if err != nil || !found {
			return err
		}
		act := ProjectRead
		if land {
			act = ProjectLand
			top, err := a.AgentCeiling(ctx, p.OrgID)
			if err != nil || top != RoleNone && !top.AtLeast(RoleContributor) {
				return err
			}
		}
		d, err := a.Decide(ctx, ActorOf(u), act, ProjectRes(p))
		seen = d.Allowed
		return err
	}
	var err error
	if rls.From(ctx).Covers(rls.Scope{Org: p.OrgID}) {
		err = check(ctx)
	} else {
		err = db.Seeing(ctx, p.OrgID, "authz: qué ve un agente que creó o cambió un webhook", check) // idioma: no
	}
	return seen && err == nil, err
}
