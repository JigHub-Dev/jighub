package accounts

import (
	"context"

	"jighub/internal/store"
)

// PendingInvites son las invitaciones por nombre a la organización que nadie ha contestado. Pide lo mismo que sus enlaces: la
// dueña en la web y, con un token, org.invites marcado.
func (s *Service) PendingInvites(ctx context.Context, c Caller, org store.Organization) ([]store.ListOrgMemberInvitesRow, error) {
	act, res, kind, name := linkPerm(c, org, nil)
	if err := s.must(ctx, c, act, res, &org.ID, kind, name); err != nil {
		return nil, err
	}
	return s.q.ListOrgMemberInvites(ctx, org.ID)
}
