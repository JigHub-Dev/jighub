package accounts

// Pedir que renueven un acceso a proyecto que caduca (docs/diseno/accesos-con-caducidad.md). Es la petición de acceso de
// siempre (accesos_peticiones.go) por el mismo rol que ya se tiene con fecha; aceptarla solo alarga la fecha.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// AccessRenewWindow es con cuánta antelación se puede pedir la renovación.
const AccessRenewWindow = 30 * 24 * time.Hour

// datedRole es el acceso directo y con fecha, todavía vivo, de una cuenta en un proyecto.
func (s *Service) datedRole(ctx context.Context, p store.Project, user uuid.UUID) (r store.ProjectRole, ok bool, err error) {
	err = s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) error {
		row, err := q.GetProjectRoleChain(ctx, store.GetProjectRoleChainParams{Project: p.ID, Member: user})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		r, ok = row, row.ExpiresAt.Valid && row.ExpiresAt.Time.After(s.now()) && authz.Role(row.Role) != authz.RoleOwner
		return nil
	})
	return r, ok, err
}

// RenewableAccess es el rol con fecha de quien llama que ya se puede pedir renovar, y hasta cuándo vale. ok es falso si no hay.
func (s *Service) RenewableAccess(ctx context.Context, p store.Project, user uuid.UUID) (role authz.Role, until time.Time, ok bool, err error) {
	r, dated, err := s.datedRole(ctx, p, user)
	if err != nil || !dated || r.ExpiresAt.Time.Sub(s.now()) > AccessRenewWindow {
		return "", time.Time{}, false, err
	}
	return authz.Role(r.Role), r.ExpiresAt.Time, true, nil
}

// AccessRenewals dice cuáles de las peticiones pendientes son renovaciones, y cuándo vence lo que se tiene. Para quien ve la
// lista.
func (s *Service) AccessRenewals(ctx context.Context, c Caller, p store.Project) (map[uuid.UUID]time.Time, error) {
	if err := s.must(ctx, c, authz.ProjectSettings, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return nil, err
	}
	out := map[uuid.UUID]time.Time{}
	err := s.txIn(ctx, &p.OrgID, func(ctx context.Context, q *store.Queries) error {
		rows, err := q.ListAccessRequestRenewals(ctx, p.ID)
		for _, r := range rows {
			out[r.ID] = r.ExpiresAt.Time
		}
		return err
	})
	return out, err
}
