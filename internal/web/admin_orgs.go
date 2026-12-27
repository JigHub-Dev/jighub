package web

// Lo que ocupa una organización, para quien administra la instalación (/admin/organizaciones/{org}).

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
)

func (s *Server) adminOrgSpace(ctx context.Context, org uuid.UUID) (out vadmin.AdminOrgSpace) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	fail := func(err error) vadmin.AdminOrgSpace {
		slog.WarnContext(ctx, "administración: no se pudo medir el espacio de la organización", "error", err)
		return vadmin.AdminOrgSpace{Error: true}
	}
	owner, err := s.space.OwnerOf(ctx, org)
	if err != nil {
		return fail(err)
	}
	if owner.Person {
		u, err := s.q.GetUser(ctx, owner.ID)
		if err != nil {
			return fail(err)
		}
		out.Person = u.Handle
	}
	ov, err := s.space.Overview(ctx, owner)
	if err != nil {
		return fail(err)
	}
	out.Used, out.Limit = vadmin.AdminSize(ctx, ov.Used()), textos.OrgANoLimit.T(ctx)
	if ov.Limit != nil {
		out.Limit = vadmin.AdminSize(ctx, *ov.Limit)
	}
	return out
}
