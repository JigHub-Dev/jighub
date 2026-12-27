package accounts

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// MailPendingApproval avisa de un acceso recién dado (token, autorización, sesión o política de CI) que alguna organización
// tiene que aprobar. La petición que lo crea no ve las reglas de esas organizaciones: se mira en mantenimiento, con el acceso
// ya guardado. Si no espera en ninguna, no manda nada. Un aviso que falla no deshace el acceso.
func MailPendingApproval(ctx context.Context, q store.Querier, id uuid.UUID) {
	ctx = rls.Maintenance(ctx, "aviso: un acceso nuevo espera la aprobación de una organización") // idioma: no
	err := q.MailOwnersTokenPending(ctx, id)
	if err == nil {
		err = q.MailIssuerTokenPending(ctx, id)
	}
	if err != nil {
		slog.Error("accesos: no se pudo avisar del acceso que espera aprobación", "acceso", id, "error", err)
	}
}
