package porrevisar

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/store"
)

// deploys son los despliegues que esperan el visto bueno de actor: una persona con permiso de aprobar.
func (s Service) deploys(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, ids []uuid.UUID, o Options) ([]Item, error) {
	if !actor.IsHuman() {
		return nil, nil
	}
	rows, err := s.Q.ListDeploymentsAwaitingMe(ctx, store.ListDeploymentsAwaitingMeParams{ProjectIds: ids, Me: actor.ID, MaxRows: o.rows()})
	if err != nil {
		return nil, err
	}
	may := map[uuid.UUID]bool{}
	var out []Item
	for _, r := range rows {
		p, ok := byID[r.ProjectID]
		if !ok {
			continue
		}
		can, seen := may[p.ID]
		if !seen {
			can = s.Authz.Can(ctx, actor, authz.ProjectApprove, authz.ProjectRes(p))
			may[p.ID] = can
		}
		if !can {
			continue
		}
		it := Item{Kind: KindDeploy, Project: p.ID, Deployment: r.ID.String(), Environment: r.Environment, Tx: uint64(r.Tx),
			Retires: r.Retires,
			Title:   DeployTitle(ctx, uint64(r.Tx), r.Environment), AskedBy: r.RequestedBy, Note: r.Note, Since: r.CreatedAt.Time}
		// Lo que jighub pidió solo, y lo de un entorno que lo pone, no lo puede aprobar quien escribió lo que entra.
		switch {
		case !r.AuthorsExcluded:
		case o.Later:
			it.party = &partyCheck{env: r.EnvironmentID}
		default:
			wrote, err := deployments.WroteIncoming(ctx, s.Q, p, r.EnvironmentID, uint64(r.Tx), actor)
			if err != nil {
				return nil, err
			}
			if wrote {
				continue
			}
		}
		out = append(out, it)
	}
	return out, nil
}
