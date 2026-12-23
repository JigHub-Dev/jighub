package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/wiki"
)

// Las páginas borradas de la wiki: verlas y restaurarlas. Eliminar su texto para siempre no está en la API.
//
//	GET  …/wiki/deleted                 las que quien pide puede restaurar
//	POST …/wiki/deleted/{id}/restore    la restaura con su historia

type wikiDeletedJSON struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"` // la dirección que tenía
	Title     string    `json:"title"`
	DeletedAt time.Time `json:"deleted_at"`
	DeletedBy string    `json:"deleted_by"`
	Hidden    bool      `json:"hidden,omitempty"`
}

// wikiDeleted pide lo mismo que escribir: solo quien puede restaurar ve qué se borró.
func (a *API) wikiDeleted(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	who, good := a.wikiWho(w, r, c)
	if !good {
		return
	}
	list, err := a.wiki.Deleted(r.Context(), wc.p, who)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := make([]wikiDeletedJSON, 0, len(list))
	for _, d := range list {
		out = append(out, wikiDeletedJSON{ID: d.ID.String(), Slug: d.Slug, Title: d.Title, DeletedAt: d.DeletedAt, DeletedBy: d.DeletedBy, Hidden: d.Hidden})
	}
	if pg, good := paginate(w, r, out, func(d wikiDeletedJSON) string { return d.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) wikiUndelete(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failWiki(w, wiki.ErrNotFound)
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	slug, err := a.wiki.Undelete(r.Context(), wc.p, who, id, c.ip)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	a.wikiSaved(w, r, wc, who, slug, http.StatusOK)
}
