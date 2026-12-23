package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/symbols"
	"jighub/internal/usos"
)

// GET /api/v1/search/symbols: dónde está definido un nombre, en todos los proyectos a la vez (internal/usos,
// docs/diseno/SIMBOLOS.md). Gasta el hueco y la cuota de una búsqueda; solo lee el índice.

type globalSymbolsJSON struct {
	Query   string             `json:"query"`
	Symbols []globalSymbolJSON `json:"symbols"`
	// More dice que algún proyecto tenía más definiciones de las que van: se piden buscando en él.
	More       bool                 `json:"more"`
	Searched   int                  `json:"searched"`
	Unsearched []codeSearchSkipJSON `json:"unsearched"`
	Stopped    string               `json:"stopped,omitempty"`
	Next       string               `json:"next,omitempty"` // va en `after` para seguir
}

type globalSymbolJSON struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Tx      uint64 `json:"tx"` // el @N de ese proyecto que se miró
	symbolJSON
}

func (a *API) registerGlobalSymbols() {
	a.handle("GET /api/v1/search/symbols", a.need(a.globalSymbols))
}

func (a *API) globalSymbols(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	in := usos.SymbolQuery{Text: strings.TrimSpace(q.Get("q")), Contains: q.Get("match") != "prefix",
		Range: codesearch.Range{Org: q.Get("org"), Project: q.Get("in"), After: q.Get("after")}}
	if !knownChoice(w, http.StatusUnprocessableEntity, "invalid", "match", q.Get("match"), []string{"contains", "prefix"}) {
		return
	}
	if k := q.Get("kind"); k != "" {
		if !slices.Contains(symbols.Kinds, k) {
			failChoice(w, http.StatusBadRequest, "invalid_request", "kind", symbols.Kinds)
			return
		}
		in.Kinds = []string{k}
	}
	if l := q.Get("lang"); l != "" {
		if !slices.Contains(symbols.Langs, l) {
			failChoice(w, http.StatusBadRequest, "invalid_request", "lang", symbols.Langs)
			return
		}
		in.Langs = []string{l}
	}
	ctx := codesearch.Enter(r.Context())
	defer codesearch.Leave(ctx)
	if err := codesearch.Refused(ctx); err != nil {
		a.failCodeSearch(w, r, err)
		return
	}
	res, err := usos.Search{Authz: a.d.Authz, Q: a.d.Q}.Symbols(ctx, c.actor, in)
	codesearch.Leave(ctx)
	switch {
	case errors.Is(err, usos.ErrSymbolText):
		fail(w, http.StatusBadRequest, "invalid_request", "q es el nombre que buscas, de 2 a 100 caracteres.")
		return
	case err != nil:
		a.failCodeSearch(w, r, err)
		return
	}
	if a.t.IndexSymbols != nil {
		for _, x := range res.Index {
			a.t.IndexSymbols(r.Context(), x.ID, x.Tx)
		}
	}
	out := globalSymbolsJSON{Query: in.Text, Symbols: []globalSymbolJSON{}, More: res.More, Searched: res.Searched,
		Unsearched: []codeSearchSkipJSON{}, Stopped: symbolUsesStops[res.Stopped], Next: res.Next}
	for _, h := range res.Hits {
		out.Symbols = append(out.Symbols, globalSymbolJSON{Org: h.Org, Project: h.Slug, Tx: h.Tx, symbolJSON: symbolOf(h.Def)})
	}
	for _, x := range res.Unsearched {
		out.Unsearched = append(out.Unsearched, codeSearchSkipJSON{Org: x.Org, Project: x.Slug, Reason: x.Why})
	}
	ok(w, out)
}
