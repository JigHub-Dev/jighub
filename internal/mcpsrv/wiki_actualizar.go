package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Actualizar los enlaces tras renombrar una página.

func registerWikiRelink(srv *mcp.Server, s *session) {
	add(srv, "wiki_update_links", "Actualizar los enlaces a una página de la wiki", "Tras renombrar una página, arregla los enlaces con el nombre viejo. Pide project.land.", false, s.wikiRelink)
}

type wikiRelinkInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Page    string `json:"page" jsonschema:"dirección de la página renombrada"`
	textInput
}

func (s *session) wikiRelink(ctx context.Context, in wikiRelinkInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	path, err := wikiPagePath(base, in.Page)
	if err != nil {
		return "", err
	}
	var out struct {
		Updated []struct {
			Slug  string `json:"slug"`
			Title string `json:"title"`
		} `json:"updated"`
		Skipped []struct {
			Slug string `json:"slug"`
			Why  string `json:"why"`
		} `json:"skipped"`
		Checked int `json:"checked"`
		Total   int `json:"total"`
	}
	if err := s.post(ctx, path+"/relink", nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Updated) == 0 && len(out.Skipped) == 0 {
		t.line("%s", s.dice("No había enlaces con un nombre anterior."))
	}
	if len(out.Updated) > 0 {
		t.line("%s", s.dice("Páginas con los enlaces actualizados (page: título):"))
		t.open()
		for _, p := range out.Updated {
			t.line("- %s: %s", t.path(p.Slug), t.inline(p.Title, 200))
		}
		t.close()
	}
	if len(out.Skipped) > 0 {
		t.line("%s", s.dice("Sin cambiar (page: motivo):"))
		t.open()
		for _, p := range out.Skipped {
			t.line("- %s: %s", t.path(p.Slug), t.inline(p.Why, 200))
		}
		t.close()
	}
	if out.Total > out.Checked {
		t.line(s.dice("Se miraron %d de %d páginas: se miran hasta 8 MiB de texto."), out.Checked, out.Total)
	}
	return t.finish(), nil
}
