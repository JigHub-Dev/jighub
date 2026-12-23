package web

// Quién participa en una conversación (internal/participantes).

import (
	"context"
	"log/slog"

	"jighub/internal/conv"
	"jighub/internal/participantes"
)

// participants son los de la conversación; si no se pueden leer, la página sale sin la lista.
func (s *Server) participants(ctx context.Context, sub conv.Subject) []participantes.Participant {
	list, err := participantes.New(s.q).List(ctx, sub)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer quién participa", "error", err)
		return nil
	}
	return list
}
