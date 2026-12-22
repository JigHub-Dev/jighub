package web

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"jighub/internal/authz"
)

// closingLabel es lo que se enseña en lugar de la visibilidad mientras jig no confirma un cierre: nunca «privado» a secas de algo
// que en jig puede seguir abierto.
const closingLabel = "Privado en jighub; terminando de cerrarlo en jig"

type closingKey struct{}

// withClosing deja en la petición lo pendiente de cerrar en jig, que se lee una vez y solo si alguna página enseña visibilidad.
func (s *Server) withClosing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		read := sync.OnceValue(func() map[string]bool {
			names, err := s.q.ListPendingCloses(ctx)
			if err != nil {
				slog.ErrorContext(ctx, "visibilidad: no se pudo leer los cierres pendientes", "error", err)
			}
			pending := make(map[string]bool, len(names))
			for _, n := range names {
				pending[n] = true
			}
			return pending
		})
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, closingKey{}, read)))
	})
}

// closingOr da `label` (la visibilidad en palabras), o closingLabel si el proyecto está pendiente de cerrar en jig.
func closingOr(ctx context.Context, visibility, jigdProject, label string) string {
	if read, ok := ctx.Value(closingKey{}).(func() map[string]bool); ok && visibility != authz.VisPublic && read()[jigdProject] {
		return closingLabel
	}
	return label
}

// visLabel es la visibilidad de un proyecto en palabras.
func visLabel(ctx context.Context, visibility, jigdProject string) string {
	return closingOr(ctx, visibility, jigdProject, authz.VisibilityLabel(visibility))
}
