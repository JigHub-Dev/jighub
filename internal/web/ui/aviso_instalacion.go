package ui

import "context"

// Announcement es el aviso de la instalación que se enseña arriba de la página. Href vacío: sin enlace.
type Announcement struct {
	ID     string // lo que se manda al cerrarlo
	Text   string
	Href   string
	Action string // adónde se envía el formulario de cerrar
}

type announcementKey struct{}

// WithAnnouncement deja el aviso en el contexto con el que se pinta la página.
func WithAnnouncement(ctx context.Context, a Announcement) context.Context {
	return context.WithValue(ctx, announcementKey{}, a)
}

func announcementFrom(ctx context.Context) (Announcement, bool) {
	a, ok := ctx.Value(announcementKey{}).(Announcement)
	return a, ok
}
