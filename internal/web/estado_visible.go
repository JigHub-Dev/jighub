package web

// El estado de una cuenta junto a su nombre donde se le asigna algo o se le pide revisar (community.VisibleStatuses).

import (
	"context"
	"log/slog"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// conEstados añade a m el estado que quien mira puede ver de esas cuentas. Si no se puede leer, los nombres salen solos.
func (s *Server) conEstados(ctx context.Context, u *store.User, m map[string]vbase.StatusVM, names []string) map[string]vbase.StatusVM {
	if s.com == nil || len(names) == 0 {
		return m
	}
	got, err := s.com.VisibleStatuses(ctx, actorOf(u), names)
	if err != nil {
		slog.WarnContext(ctx, "no se pudieron leer los estados", "error", err)
		return m
	}
	for handle, st := range got {
		if m == nil {
			m = map[string]vbase.StatusVM{}
		}
		m[handle] = statusVMEn(ctx, st.Status, st.Agent)
	}
	return m
}
