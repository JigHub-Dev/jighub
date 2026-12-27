package vbase

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// BlockedMessage es lo que lee quien no puede participar porque lo bloqueó quien mantiene el proyecto: al enviar y al mirar.
var BlockedMessage = textos.ProyectoVariosBloqueado.En(idioma.ES)

type blockedKey struct{}

// WithBlocked marca una lectura de quien está bloqueado en el proyecto: sus páginas no le ofrecen comentar ni proponer.
func WithBlocked(ctx context.Context, project uuid.UUID) context.Context {
	return context.WithValue(ctx, blockedKey{}, project)
}

// Blocked dice si quien mira está bloqueado en ese proyecto.
func Blocked(ctx context.Context, project uuid.UUID) bool {
	id, ok := ctx.Value(blockedKey{}).(uuid.UUID)
	return ok && id == project
}
