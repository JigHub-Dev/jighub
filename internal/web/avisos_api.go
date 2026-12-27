package web

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/store"
)

// MentionText es el título y la ruta de una mención para los avisos de la API: las palabras de «Avisos», sin el título de
// las discusiones (pediría una consulta por fila).
func (s *Server) MentionText(n store.ListNoticesForUserRow) (title, path string) {
	ctx := idioma.Con(context.Background(), string(idioma.ES)) // lo que sale por la API va en español
	it := s.inboxNotice(ctx, n, func(_ uuid.UUID, kind, key string) string {
		if ref, _ := s.MailSubject(ctx, kind, key); ref != "" {
			return ref
		}
		return key
	})
	return it.Title, it.Href
}
