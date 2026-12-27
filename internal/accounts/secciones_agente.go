package accounts

// Secciones cambiadas por un agente: apaga y enciende con project.sections, pero encender una que tiene contenido guardado
// vuelve a enseñarlo y eso lo pide una persona.

import (
	"context"

	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// HasHiddenContent dice si la sección está apagada en p y guarda algo que encenderla volvería a enseñar. Cuenta también lo
// borrado u oculto: ante la duda, lo decide una persona.
func (s *Service) HasHiddenContent(ctx context.Context, p store.Project, sec secciones.Section) (has bool, err error) {
	if !secciones.Off(p, sec) {
		return false, nil
	}
	err = s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		has, err = sectionHasContent(ctx, q, p, sec)
		return err
	})
	return has, err
}

func sectionHasContent(ctx context.Context, q *store.Queries, p store.Project, sec secciones.Section) (bool, error) {
	switch sec {
	case secciones.Issues:
		rows, err := q.CountIssues(ctx, p.ID)
		return len(rows) > 0, err
	case secciones.Wiki:
		n, err := q.CountWikiPages(ctx, p.ID)
		return n > 0, err
	case secciones.Discussions:
		n, err := q.CountDiscussions(ctx, store.CountDiscussionsParams{ProjectID: p.ID, ShowHidden: true})
		return n > 0, err
	}
	return true, nil
}

// revealsNothing falla si el cambio enciende una sección apagada que guarda contenido.
func revealsNothing(ctx context.Context, q *store.Queries, p store.Project, issues, wiki, discussions bool) error {
	for sec, on := range map[secciones.Section]bool{secciones.Issues: issues, secciones.Wiki: wiki, secciones.Discussions: discussions} {
		if !on || !secciones.Off(p, sec) {
			continue
		}
		has, err := sectionHasContent(ctx, q, p, sec)
		if err != nil {
			return err
		}
		if has {
			return errVisto(KindForbidden, func(ctx context.Context) string {
				name := sec.Name()
				if sec == secciones.Discussions {
					name = textos.OrgESeccionDiscusiones.T(ctx)
				}
				return textos.OrgESeccionConContenido.T(ctx, name)
			})
		}
	}
	return nil
}
