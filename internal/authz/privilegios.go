package authz

// Privilegios de los miembros de una organización (internal/web/ayuda/reglas.md): lo que sus dueños quitan a quien no
// lo es. Aquí se leen y aquí se aplica lo que decide authz; lo demás lo aplica internal/accounts con estas mismas funciones.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// OwnersCreateProjectsReason es la negativa de crear proyectos donde solo los crean los dueños.
const OwnersCreateProjectsReason = "en esta organización solo sus dueños crean proyectos"

// PrivilegesOf son los privilegios puestos en una organización; sin fila, ninguno.
func PrivilegesOf(ctx context.Context, q store.Querier, org uuid.UUID) (p store.OrgMemberPrivilege, err error) {
	read := func(ctx context.Context) error {
		p, err = q.GetOrgMemberPrivileges(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) {
			p, err = store.OrgMemberPrivilege{OrgID: org}, nil
		}
		return err
	}
	if rls.From(ctx).Covers(rls.Scope{Org: org}) {
		err = read(ctx)
	} else {
		err = db.Seeing(ctx, org, "authz: privilegios de los miembros", read)
	}
	return p, err
}

// OwnerSide dice si para las políticas de miembros de org quien actúa cuenta como dueño: una persona con ese rol, o el agente
// de una persona que lo tiene. El agente de una organización nunca: su token lo emite quien no tiene por qué ser dueño.
func (a *Authorizer) OwnerSide(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	if actor.IsAnonymous() {
		return false, nil
	}
	if actor.Kind == "agent" {
		u, found, err := a.account(ctx, actor.ID)
		if err != nil || !found || u.ResponsibleUserID == nil {
			return false, err
		}
		p, found, err := a.account(ctx, *u.ResponsibleUserID)
		if err != nil || !found {
			return false, err
		}
		actor = ActorOf(p)
	}
	role, err := a.OrgRole(ctx, actor, org)
	return role == RoleOwner, err
}

// BaseRole es lo que el rol r de un miembro da en los proyectos internos y públicos, con el permiso base que tenga puesto la
// organización. Al dueño no le pesa.
func BaseRole(p store.OrgMemberPrivilege, r Role) Role {
	if top := Role(p.BaseRole); r != RoleOwner && top != RoleNone && r.Rank() > top.Rank() {
		return top
	}
	return r
}

type boardsKey struct{}

// ForBoards marca una pregunta por `org.project.create` hecha para editar tableros, no para crear un proyecto: ahí no entra la
// política de quién crea proyectos.
func ForBoards(ctx context.Context) context.Context { return context.WithValue(ctx, boardsKey{}, true) }

// createPolicy es la negativa de la política «solo los dueños crean proyectos», o "". Decide la mira cuando ya iba a decir que
// sí, así que vale para todos los caminos (rol, cargo, agente) y no cuenta nada a quien no podía de todos modos.
func (a *Authorizer) createPolicy(ctx context.Context, actor Actor, act Action, res Resource) (string, error) {
	if act != OrgProjectCreate && act != ProjectCreate || res.Kind != KindOrg || ctx.Value(boardsKey{}) != nil {
		return "", nil
	}
	p, err := PrivilegesOf(ctx, a.q, res.OrgID)
	if err != nil || !p.OwnersCreateProjects {
		return "", err
	}
	owner, err := a.OwnerSide(ctx, actor, res.OrgID)
	if err != nil || owner {
		return "", err
	}
	return OwnersCreateProjectsReason, nil
}
