package accounts

// Quitar colaboradores externos con un token (jh, la API, MCP), con org.outside.remove marcado. Corta por los mismos caminos
// que la web (externos.go): un acceso, como RemoveProjectRole; todos, como RemoveOutside.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// RemoveOutsideAccess quita a la cuenta externa uid su acceso al proyecto slug o, con slug vacío, todo lo que tiene en la
// organización. Devuelve los proyectos a los que deja de llegar; sin confirm no quita nada, solo los dice.
func (s *Service) RemoveOutsideAccess(ctx context.Context, c Caller, org store.Organization, uid uuid.UUID, slug string, confirm bool) (projects []string, err error) {
	if err := s.must(ctx, c, authz.OrgOutsideRemove, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	var role uuid.UUID
	var p store.Project
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		if _, err := outsideAccount(ctx, q, org.ID, uid); err != nil {
			return err
		}
		rows, err := q.ListOutsideAccess(ctx, store.ListOutsideAccessParams{OrgID: org.ID, Ids: []uuid.UUID{uid}})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if slug == "" || r.Slug == slug {
				projects, role = append(projects, r.Slug), r.RoleID
			}
		}
		if slug == "" {
			return nil
		}
		if len(projects) == 0 {
			return errFijo(KindNotFound, textos.OrgCAccesoYaNoExiste)
		}
		pid, err := q.GetOutsideRole(ctx, store.GetOutsideRoleParams{ID: role, OrgID: org.ID, UserID: uid})
		if err != nil {
			return err
		}
		p, err = q.GetProjectByID(ctx, pid)
		return err
	})
	if err != nil || !confirm {
		return projects, err
	}
	if slug == "" {
		return projects, s.removeOutside(ctx, c, org, uid, authz.OrgOutsideRemove)
	}
	can := s.allowed(c, authz.OrgOutsideRemove, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	const reason = "le quitaron el acceso al proyecto" // idioma: no, queda guardado con lo revocado
	var runners []uuid.UUID
	err = s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) (err error) {
		// Se vuelve a mirar dentro: pudo pasar a miembro mientras tanto.
		if _, err := outsideAccount(ctx, q, org.ID, uid); err != nil {
			return err
		}
		runners, err = removeProjectRole(ctx, q, c, p, role, reason)
		return err
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, runners, reason)
	}
	return projects, err
}
