package api

// El «no» de un miembro a quien frena el permiso base de su organización (authz/privilegios.go): su rol en ella bastaría,
// pero en los proyectos internos y públicos no cuenta entero. Sin esto se le decía «te falta el rol» que ya tiene. Solo se le
// cuenta a quien es de la organización.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// baseCap es la causa, o "" si lo que le falta no se lo quita el permiso base.
func (a *API) baseCap(ctx context.Context, c caller, org uuid.UUID, visibility string, need authz.Role) string {
	if c.actor.IsAnonymous() || need == authz.RoleNone || visibility == authz.VisPrivate {
		return ""
	}
	role, err := a.d.Authz.OrgRole(ctx, c.actor, org)
	if err != nil || !role.AtLeast(need) {
		return ""
	}
	priv, err := authz.PrivilegesOf(ctx, a.d.Q, org)
	if err != nil || authz.BaseRole(priv, role).AtLeast(need) {
		return ""
	}
	return "En esta organización ser miembro da como mucho el rol «" + authz.Role(priv.BaseRole).Label() + "» en los proyectos internos y públicos: " +
		"pide a quien dirige la organización un acceso a este proyecto, para ti o para un equipo tuyo."
}
