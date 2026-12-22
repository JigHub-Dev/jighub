package proposals

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// recordAuthorship anota por id de cuenta quién escribió y quién unió el @N que jighub acaba de entrar (trunk "" es principal).
// El cambio ya está en jig: un fallo aquí no lo deshace ni se le puede pedir a la persona que repita, así que queda en el registro.
func (s *Service) recordAuthorship(ctx context.Context, p store.Project, trunk string, tx uint64, author, merger uuid.UUID) {
	if err := autoria.RegistrarEnTronco(context.WithoutCancel(ctx), s.q, p.ID, trunk, tx, author, merger); err != nil {
		slog.Error("no se pudo registrar la autoría", "proyecto", p.Slug, "tronco", trunk, "tx", tx, "error", err)
	}
}
