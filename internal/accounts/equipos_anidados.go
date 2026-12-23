package accounts

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Equipos anidados (docs/diseno/equipos-anidados.md). Aquí se cambia el padre; lo que se hereda lo calculan las vistas
// team_lineage y team_reach.

// MaxTeamDepth es cuántos niveles de equipos hay como mucho, contando el de arriba. Lo hace cumplir la base.
const MaxTeamDepth = 5

var errParentAbove = forbidden("Ese equipo padre da acceso a proyectos por encima del tuyo, y este equipo y sus subequipos lo heredarían: que lo ponga quien ya lo tenga o un dueño de la organización.")

// Lo que llena el proveedor de identidad no pasa por nadie de jighub: colgarlo de otro, o conectarlo estando colgado,
// lo decide un dueño.
var errFedNeedsOwner = forbidden("El proveedor de identidad llena este equipo o uno de sus subequipos, y quien entre por ahí heredaría el acceso del padre: el padre se lo pone un dueño de la organización.")

var errProviderBlocked = forbidden("Este equipo cuelga de otro y quien entre heredaría su acceso: antes de que el proveedor lo llene, un dueño de la organización tiene que permitirlo en la ficha del equipo en jighub.")

// AllowProviderFill deja que el proveedor de identidad llene un equipo que cuelga de otro: lo marca como conectado, igual
// que si el proveedor lo hubiera enlazado. Solo dueños humanos.
func (s *Service) AllowProviderFill(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgSecurity, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != org.ID {
			return notFound("Ese equipo no existe.")
		}
		g, err := scimLoadGroup(ctx, q, org.ID, teamID)
		if err != nil || g.Linked {
			return err
		}
		if err := q.ScimUpsertTeamLink(ctx, store.ScimUpsertTeamLinkParams{OrgID: org.ID, TeamID: &teamID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamProviderAllow, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP}.By(c.Actor))
	})
}

// SetTeamParent pone, cambia o quita (parent nil) el equipo padre. Poner uno es dar lo que el padre da a quien está en el
// equipo y en sus subequipos, así que pide lo mismo que sumar a alguien al padre: tenerlo ya.
func (s *Service) SetTeamParent(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, parent *uuid.UUID) error {
	if err := s.must(ctx, c, teamPerm(c), authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if !c.Actor.IsHuman() {
		return forbidden("Colgar un equipo de otro lo hace una persona.")
	}
	can := s.allowed(c, teamPerm(c), authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		t, err := q.GetTeam(ctx, teamID)
		if err != nil || t.OrgID != org.ID {
			return notFound("Ese equipo no existe.")
		}
		var before, after string
		if t.ParentTeamID != nil {
			old, err := q.GetTeam(ctx, *t.ParentTeamID)
			if err != nil {
				return err
			}
			before = old.Slug
		}
		if parent != nil {
			p, err := q.GetTeam(ctx, *parent)
			if err != nil || p.OrgID != org.ID {
				return notFound("Ese equipo padre no existe.")
			}
			after = p.Slug
		}
		if before == after {
			return nil
		}
		if parent != nil {
			if err := teamWithinReach(ctx, q, c.Actor, *parent); errors.Is(err, errTeamAbove) {
				return errParentAbove
			} else if err != nil {
				return err
			}
			fed, err := q.ListProviderFedTeams(ctx, teamID)
			if err != nil {
				return err
			}
			// Las reglas de grupos del SSO también llenan equipos con quien diga el proveedor.
			ruled, err := q.CountSSORuleTeamsUnder(ctx, teamID)
			if err != nil {
				return err
			}
			if len(fed) > 0 || ruled > 0 {
				role, err := authz.New(q).OrgRole(ctx, c.Actor, org.ID)
				if err != nil {
					return err
				}
				if role != authz.RoleOwner {
					return errFedNeedsOwner
				}
			}
		}
		if err := q.SetTeamParent(ctx, store.SetTeamParentParams{Parent: parent, ID: teamID, OrgID: org.ID}); err != nil {
			return teamParentError(err)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamParentSet, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"padre": after, "padre_antes": before}}.By(c.Actor))
	})
	if errors.Is(err, errParentAbove) {
		_ = s.denied(ctx, c, &org.ID, authz.ProjectAccess, "org", org.Slug) // solo el rastro: el motivo es el de errParentAbove
	}
	if errors.Is(err, errFedNeedsOwner) {
		_ = s.denied(ctx, c, &org.ID, authz.OrgSecurity, "org", org.Slug)
	}
	return err
}

// teamParentError traduce lo que rechaza el disparador de la base.
func teamParentError(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.ConstraintName {
		case "teams_parent_cycle":
			return atField(invalid("Un equipo no puede colgar de sí mismo ni de uno de sus subequipos."), badTeamParent)
		case "teams_parent_depth":
			return atField(invalid("Los equipos anidan como mucho %d niveles.", MaxTeamDepth), badTeamParent)
		}
	}
	return err
}

// childSlugs son los hijos directos de un equipo: los que quedan sin padre si se borra.
func childSlugs(ctx context.Context, q *store.Queries, org, team uuid.UUID) ([]string, error) {
	rows, err := q.ListTeams(ctx, org)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rows {
		if r.ParentTeamID != nil && *r.ParentTeamID == team {
			out = append(out, r.Slug)
		}
	}
	return out, nil
}

// withOrphans es el detalle de auditoría al borrar un equipo: qué subequipos quedan sin padre. Vacío si no tenía.
func withOrphans(detail map[string]any, children []string) map[string]any {
	if len(children) == 0 {
		return detail
	}
	if detail == nil {
		detail = map[string]any{}
	}
	detail["subequipos_sin_padre"] = children
	return detail
}
