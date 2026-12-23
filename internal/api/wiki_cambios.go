package api

// Los cambios recientes de la wiki (internal/wiki/cambios.go): GET …/wiki/changes.

import (
	"net/http"
	"strconv"
	"time"
)

type wikiChangeJSON struct {
	Slug   string    `json:"slug"`
	Title  string    `json:"title"`
	Rev    int       `json:"rev"`
	Prev   int       `json:"prev,omitempty"` // la versión anterior de esa página; sin ella, se creó
	Note   string    `json:"note,omitempty"`
	By     string    `json:"by"`
	ByKind string    `json:"by_kind"`
	At     time.Time `json:"at"`
	URL    string    `json:"url"`
}

func (a *API) wikiChanges(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	changes, err := a.wiki.Changes(r.Context(), wc.p, who)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := make([]wikiChangeJSON, 0, len(changes))
	for _, ch := range changes {
		out = append(out, wikiChangeJSON{Slug: ch.Slug, Title: ch.Title, Rev: int(ch.Rev), Prev: int(ch.Prev), Note: ch.Note, By: ch.By, ByKind: ch.ByKind,
			At: ch.At, URL: a.webURL(wc.base + "/wiki/" + ch.Slug)})
	}
	if pg, good := paginate(w, r, out, func(e wikiChangeJSON) string { return e.Slug + "@" + strconv.Itoa(e.Rev) }, seqKey); good {
		ok(w, pg)
	}
}
