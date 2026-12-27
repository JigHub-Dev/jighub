package web

import (
	"context"

	"jighub/internal/api"
	"jighub/internal/web/vistas/vcomunidad"
)

// helpSource da la ayuda de la instalación a la API (y con ella a MCP y a la terminal): la misma que se ve en /ayuda, con lo
// apagado ya quitado, en el idioma que pide quien llama.
func helpSource(current func(context.Context) *vcomunidad.Help) api.HelpSource {
	doc := func(ctx context.Context, p *vcomunidad.HelpPage) api.HelpDoc {
		return api.HelpDoc{Page: p.Slug, Title: p.Title, Summary: p.Summary, Group: vcomunidad.GroupName(ctx, p.Group)}
	}
	return api.HelpSource{
		Search: func(ctx context.Context, q string) []api.HelpDoc {
			h, out := current(ctx), []api.HelpDoc{}
			if q == "" {
				for _, p := range h.Pages {
					out = append(out, doc(ctx, p))
				}
				return out
			}
			for _, hit := range h.Search(q) {
				d := doc(ctx, hit.Page)
				d.Anchor, d.Section = hit.Anchor, hit.Section
				d.Snippet = hit.Snippet.Before + hit.Snippet.Match + hit.Snippet.After
				out = append(out, d)
			}
			return out
		},
		Page: func(ctx context.Context, name string) (api.HelpDoc, bool) {
			p, ok := current(ctx).Page(name)
			if !ok {
				return api.HelpDoc{}, false
			}
			d := doc(ctx, p)
			d.Body = p.Src
			return d, true
		},
		Section: func(ctx context.Context, name, anchor string) (api.HelpDoc, bool) {
			p, ok := current(ctx).Page(name)
			if !ok {
				return api.HelpDoc{}, false
			}
			title, body, ok := p.Section(anchor)
			if !ok {
				return api.HelpDoc{}, false
			}
			d := doc(ctx, p)
			d.Anchor, d.Section, d.Body = anchor, title, body
			return d, true
		},
	}
}
