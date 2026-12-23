package web

// El estado de una cuenta junto a su nombre donde se le asigna algo o se le pide revisar (community.VisibleStatuses).

import (
	"context"
	"log/slog"
	"strings"

	"jighub/internal/store"
)

// conEstados añade a m el estado que quien mira puede ver de esas cuentas. Si no se puede leer, los nombres salen solos.
func (s *Server) conEstados(ctx context.Context, u *store.User, m map[string]StatusVM, names []string) map[string]StatusVM {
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
			m = map[string]StatusVM{}
		}
		m[handle] = statusVM(st.Status, st.Agent)
	}
	return m
}

// estadoDe es el estado de esa cuenta en m (vacío si no tiene o no se puede ver).
func estadoDe(m map[string]StatusVM, name string) StatusVM {
	return m[strings.ToLower(strings.TrimPrefix(name, "@"))]
}

// nombreConEstado es el texto de una opción de una lista desplegable, donde no cabe más que texto.
func nombreConEstado(m map[string]StatusVM, name string) string {
	st := estadoDe(m, name)
	var parts []string
	for _, p := range []string{st.AvailLabel, st.Message, st.Until} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if st.Empty() || len(parts) == 0 {
		return name
	}
	return name + " (" + strings.Join(parts, ", ") + ")"
}
