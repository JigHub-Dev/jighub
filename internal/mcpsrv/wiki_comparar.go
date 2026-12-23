package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Lo que separa dos versiones de una página de la wiki, sin leer las dos enteras.

func registerWikiCompare(srv *mcp.Server, s *session) {
	add(srv, "wiki_compare", "Comparar versiones de la wiki", "El diff entre dos versiones de una página (los rev salen con wiki_read y history=true). Sin to, la vigente; sin from, la anterior a to: sin nada, lo que cambió la última.", true, s.wikiCompare)
}

type wikiCompareInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Page    string `json:"page" jsonschema:"dirección de la página (la da wiki_search)"`
	From    int    `json:"from,omitempty" jsonschema:"versión de partida; sin esto, la anterior a to"`
	To      int    `json:"to,omitempty" jsonschema:"versión de llegada; sin esto, la vigente"`
	textInput
	textFromInput
}

func (s *session) wikiCompare(ctx context.Context, in wikiCompareInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	path, err := wikiPagePath(base, in.Page)
	if err != nil {
		return "", err
	}
	if in.From < 0 || in.To < 0 {
		return "", errors.New("from y to son números de versión de la página")
	}
	q := url.Values{}
	if in.From > 0 {
		q.Set("from", strconv.Itoa(in.From))
	}
	if in.To > 0 {
		q.Set("to", strconv.Itoa(in.To))
	}
	path += "/compare"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out struct {
		Slug     string `json:"slug"`
		From     int    `json:"from"`
		To       int    `json:"to"`
		Diff     string `json:"diff"`
		Added    int    `json:"added"`
		Removed  int    `json:"removed"`
		Compared bool   `json:"compared"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	from := 0
	if in.TextFrom != "" {
		id, n, err := splitTextFrom(in.TextFrom)
		if err != nil || id != "diff" {
			return "", errors.New("«text_from» de una comparación es «diff@carácter», como lo dio el aviso")
		}
		from = n
	}
	t := newText(ctx, in.textInput)
	t.line("Página %s de %s, de la versión %d a la %d: +%d -%d", t.path(out.Slug), in.Project, out.From, out.To, out.Added, out.Removed)
	switch {
	case !out.Compared:
		t.line("Los textos difieren y son demasiado grandes para compararlos línea a línea: léelos con wiki_read y rev.")
	case out.Diff == "":
		t.line("El texto es el mismo.")
	default:
		t.open()
		t.longCode(out.Diff, from, diffLimit, "diff")
		t.close()
	}
	return t.finish(), nil
}
