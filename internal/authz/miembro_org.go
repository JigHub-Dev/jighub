package authz

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// MemberNeeds es Member preguntado de una vez para los proyectos de una organización: lo que Member mira de la organización se
// mira una sola vez. Con ok falso, el actor no es miembro de ninguno. Con ok, es miembro de un proyecto que ya ve
// (VisibleProjects, que es quien comprueba que puede leerlo) si cada cuenta de needs tiene en él un rol propio, directo o por
// equipo; con needs vacío lo es de todos los que ve. Un agente arrastra así lo de quien responde por él.
func (a *Authorizer) MemberNeeds(ctx context.Context, actor Actor, org uuid.UUID) (needs []uuid.UUID, ok bool, err error) {
	if actor.IsAnonymous() || seenFrom(ctx, actor, org).IsAnonymous() || a.fromOutside(ctx, actor, org) {
		return nil, false, nil
	}
	if _, shut, err := a.fromCredential(ctx, actor, org); err != nil || shut {
		return nil, false, err
	}
	s, err := a.standing(ctx, actor)
	if err != nil || !s.ok {
		return nil, false, err
	}
	who := []Actor{actor}
	if s.sponsor != nil {
		who = append(who, *s.sponsor)
	}
	for _, w := range who {
		role, err := a.ownOrgRole(ctx, w, org)
		if err != nil {
			return nil, false, err
		}
		if role == RoleNone {
			needs = append(needs, w.ID)
		}
	}
	return needs, true, nil
}

// MaintainsAmong es Can(ProjectSettings) preguntado de una vez para proyectos de una organización que actor ya ve
// (VisibleProjects, que es quien mira lo que la organización exige). Solo una persona: lo que decide quien mantiene no se cuenta
// a un agente. directly dice en cuáles de esos proyectos la cuenta tiene un rol propio de mantenedor o más, directo o por
// equipo. project.settings no va en un rol propio (roles_propios.go), así que no se miran.
func (a *Authorizer) MaintainsAmong(ctx context.Context, actor Actor, org uuid.UUID, projects []store.Project,
	directly func(account uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error)) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if !actor.IsHuman() || actor.Disabled || len(projects) == 0 {
		return out, nil
	}
	if CodeRestricted() {
		if ok, err := reachJigd(ctx, a.q, actor); err != nil || !ok {
			return out, err
		}
	}
	seen, _, err := a.fromNetwork(ctx, seenFrom(ctx, actor, org), org)
	if err == nil {
		seen, _, err = a.fromCredential(ctx, seen, org)
	}
	if err != nil || seen.IsAnonymous() {
		return out, err
	}
	role, err := a.ownOrgRole(ctx, actor, org)
	if err != nil {
		return nil, err
	}
	base := RoleNone // lo que da ser de la organización en los proyectos que no son privados
	if role != RoleNone && role != RoleOwner {
		priv, err := PrivilegesOf(ctx, a.q, org)
		if err != nil {
			return nil, err
		}
		base = BaseRole(priv, role)
	}
	need := projectMin[ProjectSettings].role
	var rest []uuid.UUID
	for _, p := range projects {
		switch {
		case p.OrgID != org || p.RestoreClosedAt.Valid || p.QuarantinedAt.Valid || p.JigdDoubtMs != nil && role != RoleOwner:
		case actor.Token != nil && !tokenAllows(actor.Token, ProjectSettings, ProjectRes(p)):
		case role == RoleOwner || p.Visibility != VisPrivate && base.AtLeast(need):
			out[p.ID] = true
		default:
			rest = append(rest, p.ID)
		}
	}
	if len(rest) == 0 {
		return out, nil
	}
	own, err := directly(seen.ID, rest)
	if err != nil {
		return nil, err
	}
	for _, id := range rest {
		if own[id] {
			out[id] = true
		}
	}
	return out, nil
}
