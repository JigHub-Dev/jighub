package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Los enlaces rotos de la wiki, para que un agente los arregle sin leerla entera.

func registerWikiLinks(srv *mcp.Server, s *session) {
	add(srv, "wiki_broken_links", "Enlaces rotos de la wiki", "Enlaces rotos de la wiki y en qué página. Se arreglan con wiki_write y edits (old: el destino tal como está escrito), sin reenviar la página.", true, s.wikiBrokenLinks)
}

type wikiLinksInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func (s *session) wikiBrokenLinks(ctx context.Context, in wikiLinksInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Links []struct {
			Slug       string `json:"slug"`
			Target     string `json:"target"`
			Image      bool   `json:"image"`
			Section    bool   `json:"section"`
			Suggestion string `json:"suggestion"`
		} `json:"links"`
		Checked int  `json:"checked"`
		Total   int  `json:"total"`
		More    bool `json:"more"`
	}
	if err := s.get(ctx, base+"/broken-links", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Links) == 0 {
		t.line("No hay enlaces rotos en la wiki de %s (%d de %d páginas revisadas).", in.Project, out.Checked, out.Total)
		return t.finish(), nil
	}
	t.line("Enlaces rotos en la wiki de %s (page: destino), %d de %d páginas revisadas:", in.Project, out.Checked, out.Total)
	t.open()
	for _, l := range out.Links {
		note := ""
		if l.Image {
			note = " [imagen]"
		}
		if l.Section {
			note = " [falta la sección]"
		}
		if l.Suggestion != "" {
			note += " (quizá " + t.path(l.Suggestion) + ")"
		}
		t.line("- %s: %s%s", t.path(l.Slug), t.inline(l.Target, 300), note)
	}
	t.close()
	if out.More {
		t.line("Hay más (salen como mucho 500): arregla estos y vuelve a pedirlos.")
	}
	if out.Checked < out.Total {
		t.line("Se revisan hasta 8 MiB de texto: las demás páginas quedaron sin mirar.")
	}
	return t.finish(), nil
}
