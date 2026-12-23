package porrevisar

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/store"
)

// deploys son los despliegues que esperan el visto bueno de actor: una persona con permiso de aprobar.
func (s Service) deploys(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, ids []uuid.UUID) ([]Item, error) {
	if !actor.IsHuman() {
		return nil, nil
	}
	rows, err := s.Q.ListDeploymentsAwaitingMe(ctx, store.ListDeploymentsAwaitingMeParams{ProjectIds: ids, Me: actor.ID, MaxRows: maxEach})
	if err != nil {
		return nil, err
	}
	may := map[uuid.UUID]bool{}
	excluding := map[uuid.UUID]bool{} // entornos donde quien escribió lo que entra no aprueba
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
			if can {
				envs, err := s.Q.ListAllEnvironments(ctx, p.ID)
				if err != nil {
					return nil, err
				}
				for _, e := range envs {
					excluding[e.ID] = e.AuthorsExcluded
				}
			}
		}
		if can {
			// Lo que jighub pidió solo, y lo de un entorno que lo pone, no lo puede aprobar quien escribió lo que entra.
			d, err := s.Q.GetDeployment(ctx, store.GetDeploymentParams{ProjectID: p.ID, ID: r.ID})
			if err != nil {
				return nil, err
			}
			if excluding[d.EnvironmentID] || (d.RequestedByID == nil && len(d.ResponsibleIds) == 0) {
				wrote, err := deployments.WroteIncoming(ctx, s.Q, p, d.EnvironmentID, uint64(d.Tx), actor)
				if err != nil {
					return nil, err
				}
				if wrote {
					continue
				}
			}
			out = append(out, Item{Kind: KindDeploy, Project: p.ID, Deployment: r.ID.String(), Environment: r.Environment, Tx: uint64(r.Tx),
				Title: DeployTitle(uint64(r.Tx), r.Environment), AskedBy: r.RequestedBy, Note: r.Note, Since: r.CreatedAt.Time})
		}
	}
	return out, nil
}
