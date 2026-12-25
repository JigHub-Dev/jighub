package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Qué enlaza a una página: lo que hay que repasar antes de renombrarla o borrarla.

func registerWikiBacklinks(srv *mcp.Server, s *session) {
	add(srv, "wiki_backlinks", "Qué enlaza a una página de la wiki", "Las páginas de la wiki cuyo texto lleva a esta. Míralo antes de renombrarla o borrarla.", true, s.wikiBacklinks)
}

type wikiBacklinksInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Page    string `json:"page" jsonschema:"dirección de la página (la que da wiki_search)"`
	textInput
}

func (s *session) wikiBacklinks(ctx context.Context, in wikiBacklinksInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Links []struct {
			Slug     string `json:"slug"`
			Title    string `json:"title"`
			Outdated bool   `json:"outdated"`
		} `json:"links"`
		Checked int `json:"checked"`
		Total   int `json:"total"`
		Old     int `json:"outdated"`
	}
	path, err := wikiPagePath(base, in.Page)
	if err != nil {
		return "", err
	}
	if err := s.get(ctx, path+"/backlinks", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Links) == 0 {
		t.line("Ninguna página enlaza a esa.")
	} else {
		t.line("Páginas que enlazan a esa (page: título):")
		t.open()
		for _, p := range out.Links {
			t.line("- %s: %s", t.path(p.Slug), t.inline(p.Title, 200))
		}
		t.close()
	}
	if out.Old > 0 {
		t.line("Páginas que usan un nombre anterior: %d. wiki_update_links les cambia el enlace.", out.Old)
	}
	if out.Total > out.Checked {
		t.line("Se miraron %d de %d páginas: se miran hasta 8 MiB de texto.", out.Checked, out.Total)
	}
	return t.finish(), nil
}
