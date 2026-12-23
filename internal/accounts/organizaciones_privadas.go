package accounts

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Cada organización es pública o privada (docs/DECISIONES.md, 2026-12-21). De una privada no cuelga nada público: ni proyectos,
// ni tableros, ni patrocinio, ni colecciones, ni agentes con perfil.

// PublicThings es lo que impide hacer privada una organización.
type PublicThings struct {
	Projects    []store.Project
	Boards      []store.ListPublicBoardsOfOrgRow
	Sponsor     bool // página de patrocinio activa
	Collections []store.ListCollectionsOfOrgRow
	Agents      []store.User
}

// Empty dice si no queda nada por resolver.
func (p PublicThings) Empty() bool {
	return len(p.Projects) == 0 && len(p.Boards) == 0 && !p.Sponsor && len(p.Collections) == 0 && len(p.Agents) == 0
}

// SetOrgPrivate hace privada la organización, o pública. Si va a ser privada y todavía tiene algo público no cambia nada y devuelve
// la lista de lo que hay que resolver antes.
func (s *Service) SetOrgPrivate(ctx context.Context, c Caller, org store.Organization, private bool) (PublicThings, error) {
	// Con un token (jh, API, MCP) es el permiso marcado, que pide lo mismo: ser dueño.
	act := authz.OrgSettings
	if c.Actor.Token != nil {
		act = authz.OrgVisibility
	}
	if err := s.must(ctx, c, act, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return PublicThings{}, err
	}
	return s.setOrgPrivate(ctx, c, org, private)
}

// setOrgPrivate es SetOrgPrivate ya autorizado.
func (s *Service) setOrgPrivate(ctx context.Context, c Caller, org store.Organization, private bool) (PublicThings, error) {
	var left PublicThings
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		if private {
			if _, err = q.LockOrgForQuota(ctx, org.ID); err != nil { // nadie publica un proyecto mientras tanto
				return err
			}
			if left, err = publicThings(ctx, q, org); err != nil || !left.Empty() {
				return err
			}
		}
		if err = q.SetOrgPrivate(ctx, store.SetOrgPrivateParams{ID: org.ID, Private: private}); err != nil {
			return err
		}
		action := audit.OrgMadePublic
		if private {
			action = audit.OrgMadePrivate
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP}.By(c.Actor))
	})
	return left, err
}

func publicThings(ctx context.Context, q *store.Queries, org store.Organization) (left PublicThings, err error) {
	if left.Projects, err = q.ListPublicProjectsOfOrg(ctx, org.ID); err != nil {
		return left, err
	}
	if left.Boards, err = q.ListPublicBoardsOfOrg(ctx, org.ID); err != nil {
		return left, err
	}
	page, err := q.GetSponsorProfileOfOrg(ctx, &org.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return left, err
	}
	left.Sponsor = err == nil && page.Active
	if left.Collections, err = q.ListCollectionsOfOrg(ctx, &org.ID); err != nil {
		return left, err
	}
	left.Agents, err = q.ListPublicAgentsOfOrg(ctx, &org.ID)
	return left, err
}

// CheckOrgAllows rechaza una visibilidad pública en una organización privada. La usan las altas y los cambios de visibilidad de
// proyectos, también los de internal/onboarding.
func CheckOrgAllows(org store.Organization, visibility string) error {
	if org.Private && visibility == authz.VisPublic {
		return invalid("%s es una organización privada: no puede tener proyectos públicos. Sus dueños pueden hacerla pública desde su presentación.", org.Name)
	}
	return nil
}
