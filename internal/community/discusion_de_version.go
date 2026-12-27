package community

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// La discusión de anuncio de una versión: una discusión corriente de una categoría de anuncios, enlazada con la versión. La
// abre quien mantiene el proyecto, con las reglas de OpenDiscussion (NewDiscussion.Release).

// ErrReleaseDiscussed: la versión ya tiene la suya.
var ErrReleaseDiscussed = userError{textos.ComunidadDominioVersionYaDiscutida}

// ReleaseDiscussionText es el texto con el que nace. No repite las notas ni nombra la versión: el enlace a la ficha lo pinta
// la página, que mira si quien lee puede verla.
const ReleaseDiscussionText = "Aquí se conversa sobre esta versión. Sus notas y sus archivos están en su ficha." // idioma: no

// ReleaseDiscussionTitle es el título de la discusión: el de la versión o, si no dice más que la etiqueta, «Versión v1».
func ReleaseDiscussionTitle(title, tag string) string {
	title = strings.TrimSpace(title)
	if title == tag || utf8.RuneCountInString(title) < 3 {
		return "Versión " + tag // idioma: no
	}
	return title
}

// ReleaseDiscussion es la discusión de una versión; nil si no tiene. Quien llama mira si está oculta.
func (s *Service) ReleaseDiscussion(ctx context.Context, projectID, releaseID uuid.UUID) (*store.GetReleaseDiscussionRow, error) {
	d, err := s.q.GetReleaseDiscussion(ctx, store.GetReleaseDiscussionParams{ProjectID: projectID, ReleaseID: releaseID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// OpenReleaseDiscussion abre la discusión de la versión in.Release en los anuncios: la categoría «anuncios» o, si no sirve,
// la primera de anuncios sin archivar. No escribe su texto (lo hace quien llama, como en cualquier discusión).
func (s *Service) OpenReleaseDiscussion(ctx context.Context, in NewDiscussion) (store.Discussion, error) {
	var none store.Discussion
	if !in.Project.DiscussionsOn {
		return none, userError{textos.ComunidadDominioDiscusionesApagadas}
	}
	if in.Project.DiscussionsReadOnly {
		return none, userError{textos.ComunidadDominioDiscusionesSoloLectura}
	}
	if d, err := s.ReleaseDiscussion(ctx, in.Project.ID, in.Release); err != nil {
		return none, err
	} else if d != nil {
		return none, ErrReleaseDiscussed
	}
	cats, err := s.Categories(ctx, in.Project.ID)
	if err != nil {
		return none, err
	}
	in.Category = ""
	for _, c := range cats {
		if c.Kind == CatAnnouncement && !c.Archived && (in.Category == "" || c.Slug == "anuncios") {
			in.Category = c.Slug
		}
	}
	if in.Category == "" {
		return none, userError{textos.ComunidadDominioSinCategoriaAnuncios}
	}
	return s.OpenDiscussion(ctx, in)
}

// linkRelease enlaza, dentro de la transacción que la abre, la discusión con su versión publicada.
func linkRelease(ctx context.Context, q *store.Queries, discussion, release uuid.UUID) error {
	n, err := q.LinkDiscussionRelease(ctx, store.LinkDiscussionReleaseParams{ID: discussion, ReleaseID: release})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" { // otra petición la abrió a la vez
		return ErrReleaseDiscussed
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return userError{textos.ComunidadDominioSoloPublicadaDiscusion}
	}
	return nil
}
