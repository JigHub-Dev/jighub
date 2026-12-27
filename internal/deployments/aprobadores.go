package deployments

// Quién puede dar el visto bueno en un entorno: personas y equipos elegidos. Sin ninguno, cualquiera con permiso de aprobar.
// Elegir a alguien no le da permisos: sigue haciendo falta el de aprobar. Si lo elegido deja de existir, no aprueba nadie
// hasta que se cambie (se cierra, no se abre).

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxApprovers son las personas, y los equipos, que caben en un entorno.
const MaxApprovers = 20

// ChosenApprovers dice si el entorno limita quién da el visto bueno.
func (e Environment) ChosenApprovers() bool { return len(e.approverIDs)+len(e.approverTeamIDs) > 0 }

// approvers lee lo escrito: nombres de usuario y equipos como «organización/equipo».
func (s *Service) approvers(ctx context.Context, p store.Project, written []string) (users, teams []uuid.UUID, err error) {
	users, teams = []uuid.UUID{}, []uuid.UUID{}
	for _, w := range written {
		w = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(w), "@"))
		if w == "" {
			continue
		}
		if strings.Contains(w, "/") {
			id, err := s.teamNamed(ctx, p, w)
			if err != nil {
				return nil, nil, err
			}
			if !slices.Contains(teams, id) {
				teams = append(teams, id)
			}
			continue
		}
		u, err := s.q.GetUserByHandleLower(ctx, w)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
		if err != nil || u.Kind == "agent" || !s.CanView(ctx, authz.ActorOf(u), p) || !s.authz.Can(ctx, authz.ActorOf(u), authz.ProjectApprove, authz.ProjectRes(p)) {
			return nil, nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaANoPuedeAprobar.T(ctx, w) })
		}
		if !slices.Contains(users, u.ID) {
			users = append(users, u.ID)
		}
	}
	if len(users) > MaxApprovers || len(teams) > MaxApprovers {
		return nil, nil, invalidEntregaA(func(ctx context.Context) string {
			return textos.EntregaAMaxAprobadores.T(ctx, MaxApprovers, MaxApprovers)
		})
	}
	return users, teams, nil
}

// approverNames son los elegidos como se escriben. Lo que ya no existe no se nombra.
func (s *Service) approverNames(ctx context.Context, p store.Project, e Environment) ([]string, error) {
	var out []string
	for _, id := range e.approverIDs {
		u, err := s.q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, u.Handle)
	}
	teams, err := s.teamNames(ctx, p, e.approverTeamIDs)
	if err != nil {
		return nil, err
	}
	return append(out, teams...), nil
}

// teamNamed es el equipo escrito como «organización/equipo», de la organización del proyecto.
func (s *Service) teamNamed(ctx context.Context, p store.Project, written string) (uuid.UUID, error) {
	i := strings.LastIndexByte(written, '/')
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return uuid.Nil, err
	}
	team, err := s.q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: p.OrgID, Slug: written[i+1:]})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !strings.EqualFold(org.Slug, written[:i]) {
		return uuid.Nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaANoHayEquipo.T(ctx, written) })
	}
	return team.ID, err
}

// teamNames son esos equipos como se escriben. Lo que ya no existe no se nombra.
func (s *Service) teamNames(ctx context.Context, p store.Project, ids []uuid.UUID) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range ids {
		t, err := s.q.GetTeam(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, org.Slug+"/"+t.Slug)
	}
	return out, nil
}

// inTeams dice si la cuenta está en alguno de esos equipos.
func (s *Service) inTeams(ctx context.Context, teams []uuid.UUID, user uuid.UUID) (bool, error) {
	for _, team := range teams {
		ok, err := s.q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: team, UserID: user})
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// chosen dice si la cuenta está entre quienes aprueban en el entorno.
func (s *Service) chosen(ctx context.Context, e Environment, user uuid.UUID) (bool, error) {
	if slices.Contains(e.approverIDs, user) {
		return true, nil
	}
	return s.inTeams(ctx, e.approverTeamIDs, user)
}

// Approvers son las cuentas elegidas para aprobar en ese entorno, con las de sus equipos; nil si el entorno no limita.
func (s *Service) Approvers(ctx context.Context, p store.Project, name string) ([]uuid.UUID, error) {
	env, err := s.Environment(ctx, p, name)
	if err != nil || !env.ChosenApprovers() {
		return nil, err
	}
	out := slices.Clone(env.approverIDs)
	for _, team := range env.approverTeamIDs {
		members, err := s.q.ListTeamMembers(ctx, team)
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			if m.Kind != "agent" && !slices.Contains(out, m.ID) {
				out = append(out, m.ID)
			}
		}
	}
	return out, nil
}
