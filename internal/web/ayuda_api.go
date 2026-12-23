package web

import "jighub/internal/api"

// helpSource da la ayuda de la instalación a la API (y con ella a MCP y a la terminal): la misma que se ve en /ayuda, con lo
// apagado ya quitado.
func helpSource(current func() *Help) api.HelpSource {
	doc := func(p *HelpPage) api.HelpDoc {
		return api.HelpDoc{Page: p.Slug, Title: p.Title, Summary: p.Summary, Group: p.Group}
	}
	return api.HelpSource{
		Search: func(q string) []api.HelpDoc {
			h, out := current(), []api.HelpDoc{}
			if q == "" {
				for _, p := range h.Pages {
					out = append(out, doc(p))
				}
				return out
			}
			for _, hit := range h.Search(q) {
				d := doc(hit.Page)
				d.Anchor, d.Section = hit.Anchor, hit.Section
				d.Snippet = hit.Snippet.Before + hit.Snippet.Match + hit.Snippet.After
				out = append(out, d)
			}
			return out
		},
		Page: func(name string) (api.HelpDoc, bool) {
			p, ok := current().Page(name)
			if !ok {
				return api.HelpDoc{}, false
			}
			d := doc(p)
			d.Body = p.src
			return d, true
		},
		Section: func(name, anchor string) (api.HelpDoc, bool) {
			p, ok := current().Page(name)
			if !ok {
				return api.HelpDoc{}, false
			}
			title, body, ok := p.section(anchor)
			if !ok {
				return api.HelpDoc{}, false
			}
			d := doc(p)
			d.Anchor, d.Section, d.Body = anchor, title, body
			return d, true
		},
	}
}
