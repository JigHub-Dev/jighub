package web

import (
	"context"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// PendingNoticeForTest expone el aviso de una invitación a la organización.
func (s *Server) PendingNoticeForTest(ctx context.Context, by store.User, org store.Organization, handle string) (string, string, notify.Event, bool) {
	n, ok := s.pendingNotice(ctx, by, org, nil, handle)
	return n.To, n.Dest, n.Event, ok
}
