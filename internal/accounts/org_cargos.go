package accounts

// Cargos de una organización (authz/cargos.go). Darlos es dar poder: lo hace un dueño con su sesión, nunca un token. Un dueño
// ya tiene todo lo que un cargo suma, así que no da más de lo que tiene.

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// SetOrgDuty da (on) o quita un cargo a un miembro.
func (s *Service) SetOrgDuty(ctx context.Context, c Caller, org store.Organization, handle, duty string, on bool) error {
	res := authz.OrgRes(org.ID)
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return s.denied(ctx, c, &org.ID, authz.OrgSettings, "org", org.Slug)
	}
	if err := s.must(ctx, c, authz.OrgSettings, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if !slices.Contains(authz.Duties, duty) {
		return errFijo(KindInvalid, textos.OrgHCargoNoExiste)
	}
	handle = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@"))
	can := s.allowed(c, authz.OrgSettings, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		members, err := q.ListOrgMembers(ctx, org.ID)
		if err != nil {
			return err
		}
		var who uuid.UUID
		for _, m := range members {
			if strings.EqualFold(m.Handle, handle) {
				if on && (m.Kind == "agent" || m.DisabledAt.Valid) {
					return errFijo(KindInvalid, textos.OrgHCargoCuentaActiva)
				}
				who = m.UserID
				break
			}
		}
		if who == uuid.Nil {
			return errCon1(KindNotFound, textos.OrgHCargoNoMiembro, handle)
		}
		var n int64
		action := audit.OrgDutyRemoved
		if on {
			action = audit.OrgDutyGranted
			by := c.Actor.ID
			n, err = q.InsertOrgDuty(ctx, store.InsertOrgDutyParams{OrgID: org.ID, UserID: who, Duty: duty, GrantedBy: &by})
		} else {
			n, err = q.DeleteOrgDuty(ctx, store.DeleteOrgDutyParams{OrgID: org.ID, UserID: who, Duty: duty})
		}
		if err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "user", ResourceID: handle, IP: c.IP,
			Detail: map[string]any{"cargo": duty}}.By(c.Actor))
	})
}
