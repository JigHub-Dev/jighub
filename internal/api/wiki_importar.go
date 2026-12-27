package api

// Traer una página de wiki con sus versiones de la exportación de un proyecto: POST …/wiki/import-page (`jh org importar`).
// Cada versión queda a nombre de «zip:…», sin cuenta, con las menciones y referencias neutralizadas; una página que ya existe
// no se toca.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/wiki"
)

const (
	wikiPageMax      = 16 << 20
	wikiPageVersions = 200 // anteriores por página
)

type wikiVersionIn struct {
	Title  string `json:"title,omitempty"`
	Body   string `json:"body"`
	Note   string `json:"note,omitempty"`
	Author string `json:"author,omitempty"`
}

type wikiPageImportIn struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	Note   string `json:"note,omitempty"`
	Author string `json:"author,omitempty"`
	// Older son las versiones anteriores, la más vieja primero.
	Older []wikiVersionIn `json:"older,omitempty"`
}

type wikiPageImportJSON struct {
	Created  bool `json:"created"`
	Existing bool `json:"existing"` // ya había una página en esa dirección: no se toca
}

func (a *API) wikiImportPage(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, wc.p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", wc.p.ID.String())
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	var in wikiPageImportIn
	if !readBody(w, r, &in, bodyRules{max: wikiPageMax, strict: true}) {
		return
	}
	if len(in.Older) > wikiPageVersions {
		fail(w, http.StatusUnprocessableEntity, "invalid", "La página trae demasiadas versiones.")
		return
	}
	c, p, good := a.stillMay(w, r, c, wc.p, authz.ProjectSettings) // recibir pudo tardar
	if !good {
		return
	}
	wc.p = p
	who, good := a.wikiWho(w, r, c)
	if !good {
		return
	}
	release, err := a.wiki.StartImport(r.Context(), wc.p, who) // comprueba que puede escribir la wiki
	if err != nil {
		a.failWiki(w, err)
		return
	}
	defer release()
	draft := wiki.Draft{Title: in.Title, Body: in.Body, Note: in.Note, Author: importedAuthor(in.Author)}
	for _, v := range in.Older {
		draft.Older = append(draft.Older, wiki.Draft{Title: v.Title, Body: v.Body, Note: v.Note, Author: importedAuthor(v.Author)})
	}
	res, err := a.wiki.Import(r.Context(), wc.p, who, []wiki.Draft{draft}, nil)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	if len(res.Skipped) > 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", res.Skipped[0].Why)
		return
	}
	ok(w, wikiPageImportJSON{Created: res.Created > 0, Existing: res.Existing > 0})
}
