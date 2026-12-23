package notify

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// IntegrationOwners dice a quién avisar de que algo conectado (un webhook, el envío a git) dejó de funcionar: quien lo puso,
// si aún puede arreglarlo; si es un agente, él y quien responde por él; y, si no queda ninguna persona, quienes administran
// (p) o las dueñas de la organización (p nil: es de toda ella).
func IntegrationOwners(ctx context.Context, q store.Querier, az *authz.Authorizer, org uuid.UUID, p *store.Project, createdBy *uuid.UUID) ([]uuid.UUID, error) {
	ctx = authz.WithoutOrigin(authz.WithSession(ctx, nil))
	var out []uuid.UUID
	person := false
	if createdBy != nil {
		u, err := q.GetUser(ctx, *createdBy)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return nil, err
		case u.DisabledAt.Valid:
		case !authz.ActorOf(u).IsHuman():
			out = append(out, u.ID)
			if u.ResponsibleUserID != nil {
				out, person = append(out, *u.ResponsibleUserID), true
			}
		case p == nil:
			owners, err := q.ListOrgOwnerIDs(ctx, org)
			if err != nil {
				return nil, err
			}
			if slices.Contains(owners, u.ID) {
				out, person = append(out, u.ID), true
			}
		case az.Can(ctx, authz.ActorOf(u), authz.ProjectSettings, authz.ProjectRes(*p)):
			out, person = append(out, u.ID), true
		}
	}
	if person {
		return out, nil
	}
	var rest []uuid.UUID
	var err error
	if p == nil {
		rest, err = q.ListOrgOwnerIDs(ctx, org)
	} else {
		rest, err = Maintainers(ctx, q, az, *p)
	}
	if err != nil {
		return nil, err
	}
	for _, id := range rest {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}
