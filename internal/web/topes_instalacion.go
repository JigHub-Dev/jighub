package web

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/authz"
	"jighub/internal/politica"
	"jighub/internal/politica/aplicar"
)

// instanceCapsBridge es lo que la API usa para leer y cambiar los topes de la instalación: después de cambiarlos cierra en
// jig lo que haya quedado apuntado, sin esperar a la tarea de fondo.
type instanceCapsBridge struct{ s *Server }

func (b instanceCapsBridge) Read(ctx context.Context) (politica.Limits, error) {
	return politica.Read(ctx, b.s.q)
}

func (b instanceCapsBridge) Set(ctx context.Context, change aplicar.Change, opt aplicar.Options) (aplicar.Result, error) {
	res, err := aplicar.Set(ctx, b.s.pool, change, opt)
	if err != nil {
		return res, err
	}
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if left, err := b.s.accounts.RetryPendingCloses(authz.AsSystem(after)); err != nil || left > 0 {
		slog.WarnContext(ctx, "topes: quedan cierres pendientes en jig; se reintentan solos", "quedan", left, "error", err)
	}
	return res, nil
}
