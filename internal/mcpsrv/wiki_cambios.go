package mcpsrv

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Qué se ha tocado en la wiki, para ponerse al día sin leerla entera.

func registerWikiChanges(srv *mcp.Server, s *session) {
	add(srv, "wiki_changes", "Cambios recientes de la wiki", "Los últimos guardados de la wiki de un proyecto: página, rev, anterior, quién, cuándo y por qué. Para ver lo que cambió uno, wiki_compare con su page, from=anterior y to=rev.", true, s.wikiChanges)
}

type wikiChangesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	cursorInput
	textInput
}

func (s *session) wikiChanges(ctx context.Context, in wikiChangesInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	var list page[struct {
		Slug   string    `json:"slug"`
		Rev    int       `json:"rev"`
		Prev   int       `json:"prev"`
		Note   string    `json:"note"`
		By     string    `json:"by"`
		ByKind string    `json:"by_kind"`
		At     time.Time `json:"at"`
	}]
	if err := s.get(ctx, withCursor(base+"/changes?limit=50", in.Cursor), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return "La wiki de " + in.Project + " no tiene cambios.", nil
	}
	t := newText(ctx, in.textInput)
	t.line("Cambios recientes en la wiki de %s (page: rev, anterior; quién, cuándo, motivo):", in.Project)
	t.open()
	for _, c := range list.Data {
		t.line("- %s: %d, %d; %s, %s. %s", t.path(c.Slug), c.Rev, c.Prev, t.who(person{Handle: c.By, Kind: c.ByKind}), day(c.At), t.inline(c.Note, 240))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}
