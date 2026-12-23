package api

import "net/http"

// PUT y DELETE …/wiki/pages/{slug}/pin: fijar una página al principio del índice y soltarla.

func (a *API) wikiPin(w http.ResponseWriter, r *http.Request, c caller) {
	a.wikiSetPin(w, r, c, true)
}

func (a *API) wikiUnpin(w http.ResponseWriter, r *http.Request, c caller) {
	a.wikiSetPin(w, r, c, false)
}

func (a *API) wikiSetPin(w http.ResponseWriter, r *http.Request, c caller, pinned bool) {
	wc, good := a.wikiFor(w, r, c)
	if !good {
		return
	}
	who, good := a.wikiWho(w, r, c)
	if !good {
		return
	}
	if err := a.wiki.Pin(r.Context(), wc.p, who, r.PathValue("slug"), pinned); err != nil {
		a.failWiki(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
