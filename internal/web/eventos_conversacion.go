package web

import (
	"context"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// announceDiscussionState cuenta al gancho de la conversación (webhooks y GET …/events) lo que cambió al cerrar, reabrir,
// bloquear o desbloquear una discusión. d es como estaba antes: repetir la acción no vuelve a avisar.
func (s *Server) announceDiscussionState(ctx context.Context, ref vbase.ProjectRef, u store.User, d store.Discussion, act string) {
	var occurred string
	switch {
	case act == "cerrar" && d.State != "cerrada":
		occurred = conv.OccurredDiscussionClosed
	case act == "reabrir" && d.State == "cerrada":
		occurred = conv.OccurredDiscussionReopened
	case act == "bloquear" && !d.Locked:
		occurred = "locked"
	case act == "desbloquear" && d.Locked:
		occurred = "unlocked"
	default:
		return
	}
	s.conv.Announce(ctx, discussionSubject(ref, d.Number), convActor(u), occurred)
}
