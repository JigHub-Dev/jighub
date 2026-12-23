package web

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// La señal «Busca ayuda» en la galería del inicio y en la página de una organización (internal/community/busca_ayuda.go).

func helpWantedTitle(n int) string {
	return numPlural(n, "tarea libre para empezar", "tareas libres para empezar")
}

// helpWanted lee las tareas libres de esos proyectos para quien mira. Si falla, la página sale sin la señal.
func (s *Server) helpWanted(ctx context.Context, u *store.User, ids []uuid.UUID) map[uuid.UUID]int {
	var viewer *uuid.UUID
	if u != nil {
		root := community.Root(*u)
		viewer = &root
	}
	n, err := s.com.HelpWanted(ctx, ids, viewer)
	if err != nil {
		slog.Warn("no se pudo leer quién busca ayuda", "error", err)
	}
	return n
}

// markHelpWantedGallery pone la señal en las tarjetas de la galería.
func (s *Server) markHelpWantedGallery(ctx context.Context, u *store.User, cards []community.GalleryCard) {
	ids := make([]uuid.UUID, len(cards))
	for i, c := range cards {
		ids[i] = c.ID
	}
	n := s.helpWanted(ctx, u, ids)
	for i := range cards {
		cards[i].HelpWanted = n[cards[i].ID]
	}
}

// markHelpWanted pone la señal en las tarjetas de una lista de proyectos; cards y vms van en el mismo orden (cardVMs).
func (s *Server) markHelpWanted(ctx context.Context, u *store.User, cards []community.Card, vms []CardVM) {
	ids := make([]uuid.UUID, len(cards))
	for i, c := range cards {
		ids[i] = c.Project.ID
	}
	n := s.helpWanted(ctx, u, ids)
	for i := range vms {
		if i < len(ids) {
			vms[i].HelpWanted = n[ids[i]]
		}
	}
}
