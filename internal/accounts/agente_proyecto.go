package accounts

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// GrantAgentProject da el proyecto que acaba de crear o derivar un agente a quien responde por él (dueña) y al agente lo justo
// para trabajar en él; el de un agente de organización ya es de los dueños de ella. A las personas no les da nada.
func GrantAgentProject(ctx context.Context, q *store.Queries, actor authz.Actor, p store.Project) error {
	// Sin CreatedBy, a quien lo pidió lo sacaron mientras se escribía: queda sin roles propios.
	if actor.IsHuman() || p.CreatedBy == nil || *p.CreatedBy != actor.ID {
		return nil
	}
	u, err := q.GetUser(ctx, actor.ID)
	if err != nil {
		return err
	}
	grant := func(user uuid.UUID, role authz.Role) error {
		return q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &user, Role: string(role), CreatedBy: &actor.ID})
	}
	if u.ResponsibleUserID != nil {
		if err := grant(*u.ResponsibleUserID, authz.RoleOwner); err != nil {
			return err
		}
	}
	return grant(actor.ID, authz.RoleContributor)
}
