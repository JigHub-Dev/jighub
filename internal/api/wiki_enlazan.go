package api

// Qué enlaza a una página de la wiki (internal/wiki/enlazan.go): GET …/wiki/pages/{slug}/backlinks.

import "net/http"

type wikiPageRefJSON struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	URL   string `json:"url"`
	// Outdated: enlaza todavía con una dirección anterior (POST …/relink la cambia).
	Outdated bool `json:"outdated,omitempty"`
}

type wikiBacklinksJSON struct {
	Slug    string            `json:"slug"` // la dirección de ahora de la página enlazada
	Links   []wikiPageRefJSON `json:"links"`
	Checked int               `json:"checked"`
	Total   int               `json:"total"`
	// Outdated es cuántas páginas, contando la propia, usan una dirección anterior.
	Outdated int `json:"outdated"`
}

func (a *API) wikiBacklinks(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	found, err := a.wiki.Backlinks(r.Context(), wc.p, who, r.PathValue("slug"), wc.base+"/wiki")
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := wikiBacklinksJSON{Slug: found.Page.Slug, Links: []wikiPageRefJSON{}, Checked: found.Checked, Total: found.Total}
	old := map[string]bool{}
	for _, p := range found.Old {
		old[p.Slug] = true
	}
	out.Outdated = len(found.Old)
	for _, p := range found.From {
		out.Links = append(out.Links, wikiPageRefJSON{Slug: p.Slug, Title: p.Title, URL: a.webURL(wc.base + "/wiki/" + p.Slug), Outdated: old[p.Slug]})
	}
	ok(w, out)
}
