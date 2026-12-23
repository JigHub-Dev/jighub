package ui

import "context"

// Announcement es el aviso de la instalación que se enseña arriba de la página. Href vacío: sin enlace.
type Announcement struct {
	ID     string // lo que se manda al cerrarlo
	Text   string
	Href   string
	Action string // adónde se envía el formulario de cerrar
	Report string // dónde se reporta; vacío: sin enlace
}

type announcementKey struct{}

// WithAnnouncement deja el aviso en el contexto con el que se pinta la página.
func WithAnnouncement(ctx context.Context, a Announcement) context.Context {
	return context.WithValue(ctx, announcementKey{}, a)
}

type orgAnnouncementKey struct{}

// WithOrgAnnouncement deja además el aviso de la organización de la página, para sus miembros.
func WithOrgAnnouncement(ctx context.Context, a Announcement) context.Context {
	return context.WithValue(ctx, orgAnnouncementKey{}, a)
}

type projectAnnouncementKey struct{}

// WithProjectAnnouncement deja además el anuncio del proyecto de la página, para quien puede verlo.
func WithProjectAnnouncement(ctx context.Context, a Announcement) context.Context {
	return context.WithValue(ctx, projectAnnouncementKey{}, a)
}

func projectAnnouncementFrom(ctx context.Context) (Announcement, bool) {
	a, ok := ctx.Value(projectAnnouncementKey{}).(Announcement)
	return a, ok
}

func orgAnnouncementFrom(ctx context.Context) (Announcement, bool) {
	a, ok := ctx.Value(orgAnnouncementKey{}).(Announcement)
	return a, ok
}

func announcementFrom(ctx context.Context) (Announcement, bool) {
	a, ok := ctx.Value(announcementKey{}).(Announcement)
	return a, ok
}
