package vcomunidad

// withPage devuelve una copia de la documentación con esa página en el sitio de la que tiene su misma dirección.
func (h *Help) WithPage(page *HelpPage) *Help {
	out := &Help{Lang: h.Lang, Only: h.Only, BySlug: map[string]*HelpPage{}}
	swap := func(p *HelpPage) *HelpPage {
		if p.Slug == page.Slug {
			return page
		}
		return p
	}
	for _, p := range h.Pages {
		p = swap(p)
		out.Pages = append(out.Pages, p)
		out.BySlug[p.Slug] = p
	}
	for _, sec := range h.Sections {
		copied := HelpSection{Title: sec.Title}
		for _, p := range sec.Pages {
			copied.Pages = append(copied.Pages, swap(p))
		}
		out.Sections = append(out.Sections, copied)
	}
	return out
}
