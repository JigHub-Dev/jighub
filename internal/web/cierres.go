package web

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"jighub/internal/web/vistas/vbase"
)

// withClosing deja en la petición lo pendiente de cerrar en jig, que se lee una vez y solo si alguna página enseña visibilidad.
func (s *Server) withClosing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		read := sync.OnceValue(func() map[string]bool { return s.pendingCloses(ctx) })
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, vbase.ClosingKey{}, read)))
	})
}

// pendingCloses son los proyectos de jig con un cierre de visibilidad sin aplicar.
func (s *Server) pendingCloses(ctx context.Context) map[string]bool {
	names, err := s.q.ListPendingCloses(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "visibilidad: no se pudo leer los cierres pendientes", "error", err)
	}
	pending := make(map[string]bool, len(names))
	for _, n := range names {
		pending[n] = true
	}
	return pending
}
