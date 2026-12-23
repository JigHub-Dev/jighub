package authz

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Responsibles son las personas que responden por el agente: su responsable, o las dueñas de la organización responsable.
func Responsibles(ctx context.Context, q store.Querier, agent store.User) ([]uuid.UUID, error) {
	if agent.ResponsibleUserID != nil {
		return []uuid.UUID{*agent.ResponsibleUserID}, nil
	}
	if agent.ResponsibleOrgID == nil {
		return nil, nil
	}
	rows, err := q.ListOrgMemberIDs(ctx, *agent.ResponsibleOrgID)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, r := range rows {
		if r.Role == string(RoleOwner) {
			out = append(out, r.UserID)
		}
	}
	return out, nil
}
