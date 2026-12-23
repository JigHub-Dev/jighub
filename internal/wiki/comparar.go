package wiki

// Dos versiones de una página, para verlas una frente a otra. Web, API, MCP y jh piden lo mismo aquí: sin decir cuáles, la
// vigente frente a la anterior.

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// ErrFirst es pedir lo que cambió la primera versión: no tiene anterior.
var ErrFirst = &Error{http.StatusUnprocessableEntity, "Es la primera versión de la página: no hay una anterior con la que compararla."}

// Comparison son dos versiones de una página, con su texto.
type Comparison struct {
	Page     Page
	From, To Version
}

// Compare lee las versiones from y to de la página slug (una dirección vieja vale). to 0 es la vigente; from 0, la anterior a
// to. Si alguna ya no conserva su texto devuelve ErrGone junto con lo que sí se sabe de las dos.
func (s *Service) Compare(ctx context.Context, p store.Project, who Who, slug string, from, to int32) (out Comparison, err error) {
	cur, moved, err := s.Get(ctx, p, who, slug)
	if err == nil && moved != "" {
		slug = moved
		cur, _, err = s.Get(ctx, p, who, slug)
	}
	if err != nil {
		return out, err
	}
	if to <= 0 {
		to = cur.Rev
	}
	out.Page, out.To, err = s.Version(ctx, p, who, slug, to)
	if err != nil {
		return out, err
	}
	if from <= 0 {
		if from, err = s.previous(ctx, out.Page.ID, to); err != nil {
			return out, err
		}
	}
	if _, out.From, err = s.Version(ctx, p, who, slug, from); err != nil {
		return out, err
	}
	if !out.From.Kept || !out.To.Kept {
		return out, ErrGone
	}
	return out, nil
}

// previous es el número de la versión anterior a rev. Los números pueden tener huecos: se busca, no se resta.
func (s *Service) previous(ctx context.Context, page uuid.UUID, rev int32) (int32, error) {
	rows, err := s.q.ListWikiRevisions(ctx, store.ListWikiRevisionsParams{PageID: page, Before: rev, MaxFilas: 1})
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, ErrFirst
	}
	return rows[0].Rev, nil
}
