package accounts

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const (
	maxTeamName        = 100
	maxTeamDescription = 500
)

// EditTeam cambia el nombre visible y la descripción de un equipo (nil: se queda como está). El nombre corto no cambia: por él
// se le menciona y se le pide revisión.
func (s *Service) EditTeam(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, name, desc *string) error {
	act := teamPerm(c)
	if err := s.must(ctx, c, act, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if name != nil {
		v := strings.TrimSpace(*name)
		if v == "" || utf8.RuneCountInString(v) > maxTeamName {
			return atField(invalid("El nombre del equipo tiene de 1 a %d caracteres.", maxTeamName), badTeamName)
		}
		if err := CheckVisibleName(ctx, s.q, v, org.Slug); err != nil {
			return atField(err, badTeamName)
		}
		name = &v
	}
	if desc != nil {
		v := strings.TrimSpace(*desc)
		if utf8.RuneCountInString(v) > maxTeamDescription {
			return atField(invalid("La descripción del equipo tiene como mucho %d caracteres.", maxTeamDescription), badTeamDesc)
		}
		desc = &v
	}
	can := s.allowed(c, act, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		next := store.UpdateTeamParams{ID: t.ID, OrgID: org.ID, Name: t.Name, Description: t.Description}
		if name != nil {
			next.Name = *name
		}
		if desc != nil {
			next.Description = *desc
		}
		if next.Name == t.Name && next.Description == t.Description {
			return nil
		}
		if err := q.UpdateTeam(ctx, next); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamUpdated, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"nombre": next.Name, "nombre_antes": t.Name}}.By(c.Actor))
	})
}

// SetTeamReviewRule dice cómo se reparte lo que se le pide revisar al equipo: method «turno», «carga» o vacío (apagado), y a
// cuántas personas (0: una). Lo hace quien ya puede cambiar quién está en él. No cambia quién puede revisar, aprobar ni unir:
// solo a quién de los que ya pueden le llega la petición.
func (s *Service) SetTeamReviewRule(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, method string, count int) error {
	can, byMaintainer, err := s.teamMembersPermit(ctx, c, org, teamID)
	if err != nil {
		return err
	}
	if method != "" && method != store.ReviewByTurn && method != store.ReviewByLoad {
		return atField(invalid("El reparto es «turno», «carga» o ninguno."), badTeamReviewMethod)
	}
	if count == 0 || method == "" {
		count = 1
	}
	if count < 1 || count > store.MaxReviewSplit {
		return atField(invalid("Se reparte a entre 1 y %d personas.", store.MaxReviewSplit), badTeamReviewCount)
	}
	next := store.TeamReviewRule{Method: method, Count: count}
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		if byMaintainer {
			if err := stillMaintains(ctx, q, c, org.ID, teamID); err != nil {
				return err
			}
		}
		t, err := teamOf(ctx, q, org.ID, teamID)
		if err != nil {
			return err
		}
		have, err := q.GetTeamReviewRule(ctx, t.ID)
		if err != nil || have == next {
			return err
		}
		if err := q.SetTeamReviewRule(ctx, org.ID, t.ID, next); err != nil {
			return err
		}
		shown := method
		if shown == "" {
			shown = "apagado"
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamUpdated, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"reparto_de_revisiones": shown, "a_cuantas": count}}.By(c.Actor))
	})
}

// TeamReviewRule es el reparto de un equipo de la organización. Quién puede ver el equipo lo decide quien llama.
func (s *Service) TeamReviewRule(ctx context.Context, teamID uuid.UUID) (store.TeamReviewRule, error) {
	return s.q.GetTeamReviewRule(ctx, teamID)
}
