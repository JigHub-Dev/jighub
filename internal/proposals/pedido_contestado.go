package proposals

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// closeAsk cierra los avisos con los que se le pidió algo a user sobre una propuesta, cuando ya contestó o ya no se le pide:
// lo que sale de «lo que espera por mí» no se queda pendiente en «Avisos».
func (s *Service) closeAsk(ctx context.Context, p store.Project, number int32, user uuid.UUID) {
	err := s.q.DoneAskNotices(ctx, store.DoneAskNoticesParams{Kind: string(notify.KindProposal), Subject: subjectOf(number), ProjectID: &p.ID, UserID: &user})
	if err == nil {
		err = s.q.ReadAskNotices(ctx, store.ReadAskNoticesParams{ProjectID: p.ID, UserID: &user, SubjectKind: "proposal", SubjectKey: strconv.Itoa(int(number))})
	}
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se cerró el aviso de lo ya contestado", "propuesta", number, "error", err)
	}
}
