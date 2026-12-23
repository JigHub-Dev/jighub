package web

// Lo que ocupa una organización, para quien administra la instalación (/admin/organizaciones/{org}).

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/quota"
)

// AdminOrgSpace es el espacio de una organización. Person no vacío: en un plan base sin tope a mano lo de la organización
// cuenta en el espacio de quien la creó.
type AdminOrgSpace struct {
	Used, Limit string
	Person      string
	Error       bool
}

func (s *Server) adminOrgSpace(ctx context.Context, org uuid.UUID) (out AdminOrgSpace) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	fail := func(err error) AdminOrgSpace {
		slog.WarnContext(ctx, "administración: no se pudo medir el espacio de la organización", "error", err)
		return AdminOrgSpace{Error: true}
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
	out.Used, out.Limit = quota.Size(ov.Used()), "sin tope"
	if ov.Limit != nil {
		out.Limit = quota.Size(*ov.Limit)
	}
	return out
}
