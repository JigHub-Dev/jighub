package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Borrar y restaurar páginas de la wiki. Borrar es recuperable; eliminar el texto para siempre es de personas y no está aquí.

func registerWikiDelete(srv *mcp.Server, s *session) {
	add(srv, "wiki_delete", "Borrar de la wiki", "Borra una página de la wiki (page, page_id y base_rev de wiki_read). Es recuperable con wiki_restore; no elimina el texto para siempre. Pide project.land.", false, s.wikiDelete)
	add(srv, "wiki_restore", "Restaurar en la wiki", "Sin rev restaura una página borrada (page_id de wiki_search con deleted); con rev, vuelve la página a esa versión. Pide project.land.", false, s.wikiRestore)
}

type wikiDeleteInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Page    string `json:"page" jsonschema:"dirección de la página"`
	PageID  string `json:"page_id" jsonschema:"el page_id que dio wiki_read"`
	BaseRev int    `json:"base_rev" jsonschema:"el rev que dio wiki_read"`
}

type wikiRestoreInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	PageID  string `json:"page_id" jsonschema:"page_id de la página borrada o, con rev, el que dio wiki_read"`
	Page    string `json:"page,omitempty" jsonschema:"con rev: dirección de la página"`
	BaseRev int    `json:"base_rev,omitempty" jsonschema:"con rev: el rev vigente que dio wiki_read"`
	Rev     int    `json:"rev,omitempty" jsonschema:"versión anterior a la que volver; sin esto se restaura una página borrada"`
}

type wikiDeleted struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	DeletedAt time.Time `json:"deleted_at"`
	DeletedBy string    `json:"deleted_by"`
	Hidden    bool      `json:"hidden"`
}

func (s *session) wikiDeletedList(ctx context.Context, in wikiSearchInput, base string) (string, error) {
	var list page[wikiDeleted]
	if err := s.get(ctx, withCursor(base+"/deleted?limit=100", in.Cursor), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return fmt.Sprintf(s.ficha("No hay páginas borradas que puedas restaurar en %s."), in.Project), nil
	}
	t := s.sheet(ctx, in.textInput)
	t.line("Borradas de la wiki de %s (page_id para wiki_restore):", in.Project)
	t.open()
	for _, p := range list.Data {
		t.line("- %s: %s (%s), borrada por %s el %s", p.ID, t.inline(p.Title, 160), t.path(p.Slug), t.inline(p.DeletedBy, 80), day(p.DeletedAt))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) wikiDelete(ctx context.Context, in wikiDeleteInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	path, err := wikiPagePath(base, in.Page)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.PageID)
	if id == "" || in.BaseRev <= 0 {
		return "", errors.New("para borrar di page_id y base_rev, los que dio wiki_read")
	}
	q := url.Values{"page_id": {id}, "base_rev": {strconv.Itoa(in.BaseRev)}}
	if err := s.call(ctx, http.MethodDelete, path+"?"+q.Encode(), nil, nil); err != nil {
		return "", wikiConflict(err, in.Page, in.BaseRev)
	}
	return s.dice("Borrada. Se restaura con wiki_restore y page_id ") + id + ".", nil
}

func (s *session) wikiRestore(ctx context.Context, in wikiRestoreInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.PageID)
	if id == "" || id == "." || id == ".." {
		return "", errors.New("di en page_id la página (las borradas salen con wiki_search y deleted=true)")
	}
	var out wikiPage
	if in.Rev <= 0 {
		if err := s.post(ctx, base+"/deleted/"+url.PathEscape(id)+"/restore", nil, &out); err != nil {
			return "", err
		}
	} else {
		path, err := wikiPagePath(base, in.Page)
		if err != nil {
			return "", err
		}
		if in.BaseRev <= 0 {
			return "", errors.New("para volver a una versión di en base_rev el rev que dio wiki_read")
		}
		if err := s.post(ctx, path+"/restore", map[string]any{"rev": in.Rev, "base_rev": in.BaseRev, "page_id": id}, &out); err != nil {
			return "", wikiConflict(err, in.Page, in.BaseRev)
		}
	}
	return s.dice("Restaurada la página ") + out.Slug + " (rev " + strconv.Itoa(out.Rev) + ", page_id " + out.ID + "). " + out.URL, nil
}
