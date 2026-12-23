package wiki

import (
	"context"
	"time"

	"jighub/internal/hechos"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Avisos a los webhooks de lo que pasa con las páginas (docs/WEBHOOKS.md). Nunca el cuerpo ni el motivo; de una página oculta
// quien llama no avisa. Importar una wiki no avisa página por página.

func (s *Service) avisar(ctx context.Context, p store.Project, who Who, kind string, data map[string]any) {
	ctx, cancel := context.WithTimeout(rls.WithOrg(context.WithoutCancel(ctx), p.OrgID), 30*time.Second)
	defer cancel()
	if kind == hechos.WikiCreated || kind == hechos.WikiEdited {
		// En la actividad solo queda el número: la dirección y el título salen del texto y la página se puede ocultar después.
		hechos.Apuntar(ctx, s.q, p, kind, who.Actor, map[string]any{"page": data["page"], "path": "/wiki/-/cambios"})
	}
	hechos.Sacar(ctx, s.q, p, kind, who.Actor, data)
}

func pageData(number int32, slug, title string) map[string]any {
	return map[string]any{"page": number, "slug": slug, "title": title}
}
