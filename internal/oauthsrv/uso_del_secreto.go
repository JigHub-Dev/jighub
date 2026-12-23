package oauthsrv

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
)

// noteSecretUse anota que la aplicación se autenticó con su secreto: cuándo y desde dónde, como mucho una vez por minuto y
// dirección. Si falla, la petición sigue.
func (s *Service) noteSecretUse(ctx context.Context, app uuid.UUID, ip string) {
	if _, err := s.pool.Exec(ctx, `UPDATE oauth_apps SET secret_last_used_at = now(), secret_last_used_ip = $2
		WHERE id = $1 AND (secret_last_used_at IS NULL OR secret_last_used_at < now() - interval '1 minute' OR secret_last_used_ip <> $2)`,
		app, ip); err != nil {
		slog.WarnContext(ctx, "oauth: no se pudo anotar el uso del secreto", "app", app, "error", err)
	}
}
