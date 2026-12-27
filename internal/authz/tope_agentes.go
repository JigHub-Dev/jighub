package authz

// Permisos máximos de los agentes en una organización (docs/diseno/tokens-con-sso.md, «Tope de los agentes»): su dueño dice
// hasta qué rol llega allí cualquier agente con una credencial, tenga el rol que tenga y marque lo que marque su token. Recorta
// el rol efectivo (ProjectRole, OrgRole), lo que suman los roles propios y los permisos marcados. Las personas no cambian.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/rls"
)

// AgentCeiling es el rol máximo de los agentes en la organización; vacío: sin tope.
func (a *Authorizer) AgentCeiling(ctx context.Context, org uuid.UUID) (Role, error) {
	var max string
	read := func(ctx context.Context) (err error) {
		max, err = a.q.GetOrgAgentCeiling(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	var err error
	if rls.From(ctx).Covers(rls.Scope{Org: org}) {
		err = read(ctx)
	} else {
		err = db.Seeing(ctx, org, "authz: tope de los agentes", read) // idioma: no, motivo interno
	}
	return Role(max), err
}

// ceilingFor es el tope que pesa sobre quien actúa: solo el de un agente con credencial. Sin ella no está actuando (es la
// cuenta mirada para saber qué rol tiene).
func (a *Authorizer) ceilingFor(ctx context.Context, actor Actor, org uuid.UUID) (Role, error) {
	if actor.Kind != "agent" || actor.Token == nil || org == uuid.Nil {
		return RoleNone, nil
	}
	return a.AgentCeiling(ctx, org)
}

// capAgent recorta un rol efectivo al tope.
func (a *Authorizer) capAgent(ctx context.Context, actor Actor, org uuid.UUID, role Role) (Role, error) {
	if role == RoleNone {
		return role, nil
	}
	top, err := a.ceilingFor(ctx, actor, org)
	if err != nil {
		return RoleNone, err
	}
	if top == RoleNone {
		return role, nil
	}
	return minRole(role, top), nil
}

// aboveCeiling es la razón de negar algo que pide el rol need, si la organización no deja que sus agentes lleguen a él.
func (a *Authorizer) aboveCeiling(ctx context.Context, actor Actor, res Resource, need Role) (string, error) {
	if actor.Kind != "agent" || actor.Token == nil {
		return "", nil
	}
	org, err := a.resourceOrg(ctx, res)
	if err != nil {
		return "", err
	}
	top, err := a.ceilingFor(ctx, actor, org)
	if err != nil || top == RoleNone || top.AtLeast(need) {
		return "", err
	}
	return ceilingPrefix + string(top) + ceilingAsks + string(need), nil
}

// La razón del tope va en español dentro de Decision.Reason; ReasonLabelIn la traduce al enseñarla.
const (
	ceilingPrefix = "la organización limita a sus agentes al rol " // idioma: no
	ceilingAsks   = " y esto pide "                                // idioma: no
)
