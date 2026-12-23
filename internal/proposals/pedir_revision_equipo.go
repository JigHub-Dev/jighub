package proposals

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/store"
)

// Pedir revisión a un equipo («org/equipo») es pedírsela de una vez a cada una de sus personas, también las de sus
// subequipos, que pueda unir aquí. No queda nada del equipo: cada quien tiene su petición, como si se le hubiera nombrado.
// A los agentes del equipo no: cada petición les despierta y se les nombra uno a uno, como en las menciones.

// AskTeamReview reparte la petición. found es false si el equipo no existe o quien pide no es de la organización (los
// equipos solo los ve quien es de ella, y la respuesta no distingue). may dice si a esa cuenta se le puede pedir. asked son
// las personas a las que se pidió ahora; al llegar al máximo de peticiones se para.
func (s *Service) AskTeamReview(ctx context.Context, p store.Project, pr Proposal, asker store.User, orgSlug, teamSlug string, may func(store.User) bool) (asked int, found bool, err error) {
	if pr.State != StateOpen {
		return 0, true, fail("La propuesta #%d no está abierta.", pr.Number)
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return 0, false, err
	}
	mine, err := antes.OrgSlugs(ctx, s.q, org.ID, org.Slug) // «nombreviejo/equipo» sigue llegando al equipo
	if err != nil {
		return 0, false, err
	}
	if !slices.Contains(mine, orgSlug) {
		return 0, false, nil
	}
	if in, err := s.ofOrg(ctx, org.ID, asker); err != nil || !in {
		return 0, false, err
	}
	team, err := s.q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: org.ID, Slug: teamSlug})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, err
	}
	members, err := s.q.ListTeamReachMembers(ctx, team.ID)
	if err != nil {
		return 0, true, err
	}
	for _, m := range members {
		if m.Kind == "agent" || m.ID == pr.Author.ID || m.ID == asker.ID {
			continue
		}
		target, err := s.q.GetUser(ctx, m.ID)
		if err != nil {
			return asked, true, err
		}
		if !may(target) {
			continue
		}
		done, err := s.AskReview(ctx, p, pr, asker, target)
		var full *Error
		if errors.As(err, &full) && asked > 0 {
			break
		} else if err != nil {
			return asked, true, err
		}
		if done {
			asked++
		}
	}
	return asked, true, nil
}

// ofOrg dice si la cuenta es de la organización: ella o, si es un agente, quien responde por él.
func (s *Service) ofOrg(ctx context.Context, org uuid.UUID, u store.User) (bool, error) {
	ids := []uuid.UUID{u.ID}
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		ids = append(ids, *u.ResponsibleUserID)
	}
	for _, id := range ids {
		_, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: id})
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
	}
	return false, nil
}
