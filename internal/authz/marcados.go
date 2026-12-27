package authz

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// agentMarked decide una acción de TokenMarked para un agente con el permiso en su token: el agente
// tiene que trabajar en el proyecto u organización (contribuye o más; que algo sea público no basta) y quien responde por él
// tiene que poder hacerlo ahora mismo.
// En el agente de una persona es ella; en el de una organización, quien emitió el token.
func (a *Authorizer) agentMarked(ctx context.Context, actor Actor, act Action, res Resource) (Decision, error) {
	deny := func(why string) (Decision, error) { return Decision{Reason: why}, nil }
	// Un permiso marcado no salta el tope de los agentes de la organización.
	need := projectMin[act].role
	if res.Kind == KindOrg {
		need = orgMin[act].role
	}
	if why, err := a.aboveCeiling(ctx, actor, res, need); err != nil || why != "" {
		return Decision{Reason: why}, err
	}
	role, err := Role(RoleNone), error(nil)
	if res.Kind == KindOrg {
		role, err = a.OrgRole(ctx, actor, res.OrgID)
	} else {
		role, err = a.ProjectRole(ctx, actor, res)
	}
	if err != nil {
		return Decision{}, err
	}
	if !role.AtLeast(RoleContributor) {
		return deny(textos.OrgDAgentNotHere.En(idioma.ES))
	}
	u, found, err := a.account(ctx, actor.ID)
	if err != nil || !found {
		return Decision{}, err
	}
	who := uuid.Nil
	switch {
	case u.ResponsibleUserID != nil:
		who = *u.ResponsibleUserID
	case u.ResponsibleOrgID != nil && actor.Token.Issuer != nil:
		who = *actor.Token.Issuer
	}
	p, found, err := a.account(ctx, who)
	if err != nil || !found || p.Kind == "agent" {
		return deny(textos.OrgDAgentNobody.En(idioma.ES))
	}
	d, err := a.Decide(ctx, ActorOf(p), act, res)
	if err != nil || !d.Allowed {
		return Decision{Reason: textos.OrgDAgentRespCannot.En(idioma.ES)}, err
	}
	return Decision{Allowed: true, Reason: textos.OrgDAgentMarkedOK.En(idioma.ES), Role: role}, nil
}

// CanBacked es Can y, si quien pide es un agente, además que quien responde por él pueda hacerlo ahora mismo. Para acciones
// que no son solo de una persona pero que, hechas por un agente en bloque, piden esa segunda comprobación (copiar ajustes).
func (a *Authorizer) CanBacked(ctx context.Context, actor Actor, act Action, res Resource) bool {
	d, err := a.Decide(ctx, actor, act, res)
	if err != nil || !d.Allowed {
		return false
	}
	if actor.IsHuman() {
		return true
	}
	if actor.Token == nil {
		return false
	}
	d, err = a.agentMarked(ctx, actor, act, res)
	return err == nil && d.Allowed
}
