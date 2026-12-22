package notify

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// KindAnalysis: un informe de análisis trae resultados de seguridad graves de los que no se había avisado
// (internal/analysis). Lo deja directo en la bandeja de quien mantiene, sin evento (ni webhooks del Hub ni actividad).
const KindAnalysis Kind = "analisis-grave"

// Maintainers son las personas que mantienen el proyecto y pueden entrar cambios en él: de la organización, con rol directo o
// por un equipo. ctx no debe llevar la sesión de quien hace la petición (authz.WithSession(ctx, nil)).
func Maintainers(ctx context.Context, q store.Querier, az *authz.Authorizer, p store.Project) ([]uuid.UUID, error) {
	var candidates []uuid.UUID
	members, err := q.ListOrgMemberIDs(ctx, p.OrgID)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		candidates = append(candidates, m.UserID)
	}
	roles, err := q.ListProjectRoles(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		switch {
		case r.UserID != nil:
			candidates = append(candidates, *r.UserID)
		case r.TeamID != nil:
			team, err := q.ListTeamReachMembers(ctx, *r.TeamID) // con los subequipos, que lo heredan
			if err != nil {
				return nil, err
			}
			for _, u := range team {
				candidates = append(candidates, u.ID)
			}
		}
	}
	ctx = authz.WithoutOrigin(authz.WithSession(ctx, nil))
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, id := range candidates {
		if seen[id] {
			continue
		}
		seen[id] = true
		u, err := q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		actor := authz.ActorOf(u)
		res := authz.ProjectRes(p)
		if u.DisabledAt.Valid || !actor.IsHuman() || !az.Can(ctx, actor, authz.ProjectSettings, res) || !az.Can(ctx, actor, authz.ProjectLand, res) {
			continue
		}
		out = append(out, id)
	}
	return out, nil
}
