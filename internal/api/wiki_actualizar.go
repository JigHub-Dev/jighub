package api

// Actualizar los enlaces tras renombrar una página (internal/wiki/actualizar.go): POST …/wiki/pages/{slug}/relink.

import "net/http"

type wikiRelinkSkippedJSON struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Why   string `json:"why"`
}

type wikiRelinkJSON struct {
	Slug    string                  `json:"slug"` // la dirección de ahora de la página enlazada
	Updated []wikiPageRefJSON       `json:"updated"`
	Skipped []wikiRelinkSkippedJSON `json:"skipped"`
	Checked int                     `json:"checked"`
	Total   int                     `json:"total"`
}

func (a *API) wikiRelink(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	wc, who, good := a.wikiNow(w, r, c, wc)
	if !good {
		return
	}
	done, err := a.wiki.Relink(r.Context(), wc.p, who, r.PathValue("slug"), wc.base+"/wiki")
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := wikiRelinkJSON{Slug: done.Page.Slug, Updated: []wikiPageRefJSON{}, Skipped: []wikiRelinkSkippedJSON{}, Checked: done.Checked, Total: done.Total}
	for _, p := range done.Updated {
		out.Updated = append(out.Updated, wikiPageRefJSON{Slug: p.Slug, Title: p.Title, URL: a.webURL(wc.base + "/wiki/" + p.Slug)})
	}
	for _, p := range done.Skipped {
		out.Skipped = append(out.Skipped, wikiRelinkSkippedJSON{Slug: p.Slug, Title: p.Title, Why: p.Why})
	}
	ok(w, out)
}
