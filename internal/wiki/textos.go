package wiki

// Los textos de las páginas de una vez, con su fecha: para ver cuáles nombran código que cambió después (internal/docsviejos).

import (
	"context"
	"time"

	"jighub/internal/store"
)

// PageText es una página con su texto y cuándo se escribió por última vez.
type PageText struct {
	Slug, Title, Body string
	UpdatedAt         time.Time
}

// Texts son las páginas que who puede leer, con su texto, con los mismos topes que la revisión de enlaces. total cuenta todas:
// si son más que las que van, el resto no cupo.
func (s *Service) Texts(ctx context.Context, p store.Project, who Who) (out []PageText, total int, err error) {
	items, err := s.List(ctx, p, who) // comprueba el permiso de lectura y quita las ocultas
	if err != nil {
		return nil, 0, err
	}
	release, ok := linkChecks.Acquire(ctx)
	if !ok {
		return nil, 0, ErrBusy
	}
	defer release()
	at := make(map[string]time.Time, len(items))
	for _, i := range items {
		at[i.Slug] = i.UpdatedAt
	}
	rows, err := s.q.ListWikiPageTexts(ctx, store.ListWikiPageTextsParams{ProjectID: p.ID, WithHidden: s.moderator(ctx, p, who), MaxBytes: maxChecked})
	if err != nil {
		return nil, 0, err
	}
	for _, r := range rows {
		total = int(r.Total)
		if t, listed := at[r.Slug]; listed {
			out = append(out, PageText{Slug: r.Slug, Title: r.Title, Body: r.Body, UpdatedAt: t})
		}
	}
	return out, max(total, len(out)), nil
}
