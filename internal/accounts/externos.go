package accounts

// Colaboradores externos (docs/diseno/colaboradores-externos.md): quién tiene un rol a su nombre en proyectos de la
// organización sin ser miembro. Solo lo ven y lo cambian los dueños. Quitar va por los caminos de siempre: un acceso, por
// RemoveProjectRole; todos, por el mismo corte que saca a un miembro (expel).

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// OutsidePageSize es cuántas cuentas salen por página.
const OutsidePageSize = 50

// Outside es una cuenta externa con sus accesos.
type Outside struct {
	store.ListOutsideCollaboratorsRow
	Access []store.ListOutsideAccessRow
}

// OutsideOf lee limit cuentas externas a partir de offset, con sus accesos. Quien llama ya comprobó que puede verlas.
func OutsideOf(ctx context.Context, q store.Querier, org uuid.UUID, limit, offset int32) ([]Outside, error) {
	users, err := q.ListOutsideCollaborators(ctx, store.ListOutsideCollaboratorsParams{OrgID: org, Lim: limit, Off: offset})
	if err != nil || len(users) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(users))
	out := make([]Outside, len(users))
	at := make(map[uuid.UUID]int, len(users))
	for i, u := range users {
		ids[i], out[i].ListOutsideCollaboratorsRow, at[u.ID] = u.ID, u, i
	}
	rows, err := q.ListOutsideAccess(ctx, store.ListOutsideAccessParams{OrgID: org, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		i := at[r.UserID]
		out[i].Access = append(out[i].Access, r)
	}
	return out, nil
}

// mustOwnOrg: la misma puerta que gestionar miembros (dueños, con su sesión).
func (s *Service) mustOwnOrg(ctx context.Context, c Caller, org store.Organization) error {
	return s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug)
}

// OutsideCollaborators es una página (desde 1) de cuentas externas; more dice si hay más.
func (s *Service) OutsideCollaborators(ctx context.Context, c Caller, org store.Organization, page int) (rows []Outside, more bool, err error) {
	if err := s.mustOwnOrg(ctx, c, org); err != nil {
		return nil, false, err
	}
	page = min(max(page, 1), math.MaxInt32/OutsidePageSize)
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		rows, err = OutsideOf(ctx, q, org.ID, OutsidePageSize+1, int32((page-1)*OutsidePageSize))
		return err
	})
	if len(rows) > OutsidePageSize {
		rows, more = rows[:OutsidePageSize], true
	}
	return rows, more, err
}

// OutsideInvites son los enlaces y las invitaciones por nombre a proyectos que todavía no dieron acceso a nadie.
func (s *Service) OutsideInvites(ctx context.Context, c Caller, org store.Organization) (links []store.ListOutsideLinksRow, named []store.ListOutsideNamedInvitesRow, err error) {
	if err := s.mustOwnOrg(ctx, c, org); err != nil {
		return nil, nil, err
	}
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		if links, err = q.ListOutsideLinks(ctx, org.ID); err != nil {
			return err
		}
		named, err = q.ListOutsideNamedInvites(ctx, org.ID)
		return err
	})
	return links, named, err
}

// ExportOutside son todas las cuentas externas, para descargarlas. La descarga queda en la auditoría.
func (s *Service) ExportOutside(ctx context.Context, c Caller, org store.Organization) (rows []Outside, err error) {
	if err := s.mustOwnOrg(ctx, c, org); err != nil {
		return nil, err
	}
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		if rows, err = OutsideOf(ctx, q, org.ID, math.MaxInt32, 0); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OutsideExported, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"cuentas": len(rows)}}.By(c.Actor))
	})
	return rows, err
}

// OutsideAccount es la cuenta uid si es colaboradora externa de la organización.
func (s *Service) OutsideAccount(ctx context.Context, c Caller, org store.Organization, uid uuid.UUID) (u store.User, err error) {
	if err := s.mustOwnOrg(ctx, c, org); err != nil {
		return u, err
	}
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		u, err = outsideAccount(ctx, q, org.ID, uid)
		return err
	})
	return u, err
}

func outsideAccount(ctx context.Context, q *store.Queries, org, uid uuid.UUID) (store.User, error) {
	gone := errFijo(KindNotFound, textos.OrgCNoEsExterna)
	u, err := q.GetUser(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, gone
	}
	if err != nil {
		return u, err
	}
	if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: uid}); err == nil {
		return u, errCon1(KindConflict, textos.OrgCEsDeLaOrgMiembros, u.Handle)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return u, err
	}
	if n, err := q.CountDirectRolesInOrg(ctx, store.CountDirectRolesInOrgParams{OrgID: org, UserID: uid}); err != nil {
		return u, err
	} else if n == 0 {
		return u, gone
	}
	return u, nil
}

// RemoveOutsideRole quita a una cuenta externa uno de sus accesos.
func (s *Service) RemoveOutsideRole(ctx context.Context, c Caller, org store.Organization, uid, roleID uuid.UUID) error {
	if err := s.mustOwnOrg(ctx, c, org); err != nil {
		return err
	}
	var p store.Project
	err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		if _, err := outsideAccount(ctx, q, org.ID, uid); err != nil {
			return err
		}
		pid, err := q.GetOutsideRole(ctx, store.GetOutsideRoleParams{ID: roleID, OrgID: org.ID, UserID: uid})
		if errors.Is(err, pgx.ErrNoRows) {
			return errFijo(KindNotFound, textos.OrgCAccesoYaNoExiste)
		}
		if err != nil {
			return err
		}
		p, err = q.GetProjectByID(ctx, pid)
		return err
	})
	if err != nil {
		return err
	}
	return s.RemoveProjectRole(ctx, c, p, roleID)
}

// RemoveOutside quita a una cuenta externa todo lo que tiene en la organización: los accesos suyos y de sus agentes, lo de
// ella en el alcance de tokens y autorizaciones, sus runners y las invitaciones pendientes. Es el corte de RemoveMember.
func (s *Service) RemoveOutside(ctx context.Context, c Caller, org store.Organization, uid uuid.UUID) error {
	return s.removeOutside(ctx, c, org, uid, authz.OrgMembersManage)
}

// removeOutside es RemoveOutside pidiendo act (revision_accesos.go).
func (s *Service) removeOutside(ctx context.Context, c Caller, org store.Organization, uid uuid.UUID, act authz.Action) error {
	if err := s.must(ctx, c, act, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	const reason = "se le quitó el acceso como colaborador externo" // idioma: no, queda guardado con lo revocado
	var cut CutDone
	can := s.allowed(c, act, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		u, err := outsideAccount(ctx, q, org.ID, uid)
		if err != nil {
			return err
		}
		by := c.Actor.ID
		if cut, err = expel(ctx, q, Cut{User: uid, By: &by, Org: &org.ID, Reason: reason}); err != nil {
			return err
		}
		n, err := annulUnclaimed(ctx, q, org.ID, u)
		if err != nil {
			return err
		}
		cut.Invitations += n
		if err := noticeCut(ctx, q, org, u.Handle, false, false, cut); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OutsideRemoved, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: cut.detail(map[string]any{})}.By(c.Actor))
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, cut.Runners, reason)
	}
	return err
}

// OutsideSince es la fecha de un acceso, para la API y el CSV.
func OutsideSince(r store.ListOutsideAccessRow) time.Time { return r.CreatedAt.Time.UTC() }

// OutsideExpires es cuándo caduca un acceso, o nil si no caduca.
func OutsideExpires(r store.ListOutsideAccessRow) *time.Time {
	if !r.ExpiresAt.Valid {
		return nil
	}
	t := r.ExpiresAt.Time.UTC()
	return &t
}
