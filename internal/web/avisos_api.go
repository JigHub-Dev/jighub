package web

import (
	"github.com/google/uuid"

	"jighub/internal/store"
)

// MentionText es el título y la ruta de una mención para los avisos de la API: las palabras de «Para mirar», sin el título de
// las discusiones (pediría una consulta por fila).
func (s *Server) MentionText(n store.ListNoticesForUserRow) (title, path string) {
	it := s.inboxNotice(n, func(_ uuid.UUID, kind, key string) string {
		if ref, _ := s.MailSubject(kind, key); ref != "" {
			return ref
		}
		return key
	})
	return it.Title, it.Href
}
