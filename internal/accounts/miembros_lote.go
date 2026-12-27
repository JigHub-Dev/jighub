package accounts

// Cambiar a muchos miembros de una vez, desde la web y solo personas. No decide nada por su cuenta: aplica a cada cuenta la
// misma función que la acción de una en una, con sus permisos, sus frenos y su auditoría, y cuenta a quién no se pudo y por qué.
// A los dueños y a uno mismo no se les cambia el rol ni se les quita en bloque.

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxBulkMembers es a cuántas cuentas se aplica un cambio en bloque.
const MaxBulkMembers = 200

// BulkResult dice a quién se aplicó y, de los demás, por qué no.
type BulkResult struct {
	Done    []uuid.UUID
	Skipped []BulkSkip
}

// BulkSkip es una cuenta que se quedó como estaba.
type BulkSkip struct {
	Handle, Why string
	ver         error // el «no» del que salió Why, para escribirlo en el idioma de quien lo ve
}

// WhyIn es Why en el idioma de ctx.
func (x BulkSkip) WhyIn(ctx context.Context) string {
	if x.ver != nil {
		return Mensaje(ctx, x.ver)
	}
	return x.Why
}

// one aplica fn a una cuenta. Un motivo que se le puede contar a quien lo pide deja la cuenta fuera y se sigue con las demás;
// un fallo nuestro corta.
func (res *BulkResult) one(id uuid.UUID, handle string, fn func() error) error {
	err := fn()
	var ae *Error
	switch {
	case err == nil:
		res.Done = append(res.Done, id)
	case errors.As(err, &ae):
		res.skip(handle, ae.Msg)
		res.Skipped[len(res.Skipped)-1].ver = ae
	default:
		return err
	}
	return nil
}

func (res *BulkResult) skip(handle, why string) {
	res.Skipped = append(res.Skipped, BulkSkip{Handle: handle, Why: why})
}

// bulkTargets son las cuentas marcadas que son de la organización, sin repetir. Las demás no se nombran: un identificador
// suelto no sirve para saber de quién es.
func (s *Service) bulkTargets(ctx context.Context, org store.Organization, ids []uuid.UUID) ([]store.ListOrgMembersRow, error) {
	if len(ids) == 0 {
		return nil, errFijo(KindInvalid, textos.OrgDNobodyChecked)
	}
	if len(ids) > MaxBulkMembers {
		return nil, errCon1(KindInvalid, textos.OrgDBulkMax, MaxBulkMembers)
	}
	want := map[uuid.UUID]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var rows []store.ListOrgMembersRow
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		rows, err = q.ListOrgMembers(ctx, org.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, m := range rows {
		if want[m.UserID] {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return nil, errFijo(KindNotFound, textos.OrgDNoneInOrg)
	}
	return out, nil
}

// untouchable dice por qué a m no se le cambia el rol ni se le quita en bloque; vacío si se puede.
func untouchable(ctx context.Context, c Caller, m store.ListOrgMembersRow) string {
	switch {
	case m.UserID == c.Actor.ID:
		return textos.OrgDYourOwnAccount.T(ctx)
	case m.Role == string(authz.RoleOwner):
		return textos.OrgDIsAnOwner.T(ctx)
	}
	return ""
}

// BulkMemberRole pone el mismo rol a los marcados. Nunca el de dueño: ese se propone de uno en uno.
func (s *Service) BulkMemberRole(ctx context.Context, c Caller, org store.Organization, ids []uuid.UUID, role authz.Role) (BulkResult, error) {
	var res BulkResult
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return res, err
	}
	if !role.Valid() {
		return res, atField(errFijo(KindInvalid, textos.OrgDChooseBulkRole), badLinkRole)
	}
	if role == authz.RoleOwner {
		return res, errFijo(KindInvalid, textos.OrgDNoBulkOwners)
	}
	targets, err := s.bulkTargets(ctx, org, ids)
	if err != nil {
		return res, err
	}
	for _, m := range targets {
		if why := untouchable(ctx, c, m); why != "" {
			res.skip(m.Handle, why)
		} else if m.Role == string(role) {
			res.skip(m.Handle, textos.OrgDHadRole.T(ctx))
		} else if err := res.one(m.UserID, m.Handle, func() error { return s.SetMemberRole(ctx, c, org, m.UserID, role) }); err != nil {
			return res, err
		}
	}
	return res, nil
}

// BulkRemoveMembers saca de la organización a los marcados.
func (s *Service) BulkRemoveMembers(ctx context.Context, c Caller, org store.Organization, ids []uuid.UUID) (BulkResult, error) {
	var res BulkResult
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return res, err
	}
	targets, err := s.bulkTargets(ctx, org, ids)
	if err != nil {
		return res, err
	}
	for _, m := range targets {
		if why := untouchable(ctx, c, m); why != "" {
			res.skip(m.Handle, why)
		} else if err := res.one(m.UserID, m.Handle, func() error { return s.RemoveMember(ctx, c, org, m.UserID) }); err != nil {
			return res, err
		}
	}
	return res, nil
}

// BulkTeamMembers suma a un equipo, o saca de él, a los marcados.
func (s *Service) BulkTeamMembers(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, ids []uuid.UUID, add bool) (BulkResult, error) {
	var res BulkResult
	if _, _, err := s.teamMembersPermit(ctx, c, org, teamID); err != nil {
		return res, err
	}
	in := map[uuid.UUID]bool{}
	err := s.tx(ctx, &org.ID, func(q *store.Queries) error {
		if _, err := teamOf(ctx, q, org.ID, teamID); err != nil {
			return err
		}
		members, err := q.ListTeamMembers(ctx, teamID)
		if err != nil {
			return err
		}
		for _, m := range members {
			in[m.ID] = true
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	targets, err := s.bulkTargets(ctx, org, ids)
	if err != nil {
		return res, err
	}
	for _, m := range targets {
		switch {
		case add && in[m.UserID]:
			res.skip(m.Handle, textos.OrgDInTeam.T(ctx))
		case !add && !in[m.UserID]:
			res.skip(m.Handle, textos.OrgDNotInTeam.T(ctx))
		case add:
			var above error
			err := res.one(m.UserID, m.Handle, func() error {
				err := s.AddTeamMember(ctx, c, org, teamID, m.Handle)
				if errors.Is(err, errTeamAbove) { // no depende de a quién se suma: se dice una vez
					above = err
				}
				return err
			})
			if above != nil {
				return BulkResult{}, above
			}
			if err != nil {
				return res, err
			}
		default:
			if err := res.one(m.UserID, m.Handle, func() error { return s.RemoveTeamMember(ctx, c, org, teamID, m.UserID) }); err != nil {
				return res, err
			}
		}
	}
	return res, nil
}
