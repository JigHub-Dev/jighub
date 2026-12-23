package wiki

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Ocultar una imagen por moderación: no se borra, deja de servirse, de listarse y de exportarse. La ocultan y la restauran las
// personas que mantienen el proyecto, que la siguen viendo aparte.

// ErrHiddenImage es lo que responde restaurar lo que no se puede.
var ErrHiddenImage = &Error{http.StatusConflict, "Esa imagen ya estaba a la vista, o la subiste tú y la ocultó otra persona."}

// HiddenImageInfo es una imagen oculta, sin sus bytes.
type HiddenImageInfo struct {
	ID       uuid.UUID
	Name, By string
}

// HideImage oculta una imagen. changed es false si ya estaba oculta.
func (s *Service) HideImage(ctx context.Context, p store.Project, who Who, id uuid.UUID) (changed bool, err error) {
	if !s.moderator(ctx, p, who) {
		return false, ErrNotFound
	}
	n, err := s.q.HideWikiImage(ctx, store.HideWikiImageParams{ProjectID: p.ID, ID: id, ByID: who.User.ID})
	return n > 0, err
}

// ShowImage vuelve a enseñar una imagen oculta. Quien la subió no deshace lo que ocultó otra persona.
func (s *Service) ShowImage(ctx context.Context, p store.Project, who Who, id uuid.UUID) error {
	if !s.moderator(ctx, p, who) {
		return ErrNotFound
	}
	n, err := s.q.ShowWikiImage(ctx, store.ShowWikiImageParams{ProjectID: p.ID, ID: id, ByID: who.User.ID})
	if err == nil && n == 0 {
		return ErrHiddenImage
	}
	return err
}

// HiddenImages son las imágenes ocultas, para quien modera; a los demás, ninguna.
func (s *Service) HiddenImages(ctx context.Context, p store.Project, who Who) ([]HiddenImageInfo, error) {
	if !s.moderator(ctx, p, who) {
		return nil, nil
	}
	rows, err := s.q.ListHiddenWikiImages(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]HiddenImageInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, HiddenImageInfo{ID: r.ID, Name: r.Name, By: r.UploadedByName})
	}
	return out, nil
}

// HiddenImage son los bytes de una imagen oculta, para quien modera.
func (s *Service) HiddenImage(ctx context.Context, p store.Project, who Who, id uuid.UUID) (mime string, data []byte, err error) {
	if !s.moderator(ctx, p, who) {
		return "", nil, ErrNotFound
	}
	row, err := s.q.GetHiddenWikiImage(ctx, store.GetHiddenWikiImageParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return row.Mime, row.Data, err
}
