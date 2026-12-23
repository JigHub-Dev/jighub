package wiki

// Cambios recientes: los últimos guardados de toda la wiki, para ver de un vistazo qué se tocó, quién y por qué sin abrir
// página por página.

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// MaxChanges es cuántos guardados se miran atrás.
const MaxChanges = 200

// Change es un guardado de una página. Prev es la versión anterior de esa página; 0 si con él se creó.
type Change struct {
	Slug, Title string // la página, con su nombre de ahora
	Rev, Prev   int32
	Note        string
	By, ByKind  string
	ByID        *uuid.UUID
	At          time.Time
}

// Changes son los últimos guardados de las páginas que hay, del más nuevo al más viejo (como mucho MaxChanges). Las borradas no
// salen y las ocultas, solo para quien modera.
func (s *Service) Changes(ctx context.Context, p store.Project, who Who) ([]Change, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return nil, err
	}
	rows, err := s.q.ListWikiChanges(ctx, store.ListWikiChangesParams{ProjectID: p.ID, WithHidden: s.moderator(ctx, p, who), MaxFilas: MaxChanges})
	if err != nil {
		return nil, err
	}
	out := make([]Change, 0, len(rows))
	for _, r := range rows {
		out = append(out, Change{Slug: r.Slug, Title: r.Title, Rev: r.Rev, Prev: r.Prev, Note: r.Note, By: r.AuthorName, ByKind: r.AuthorKind,
			ByID: r.AuthorID, At: r.CreatedAt.Time})
	}
	return out, nil
}
