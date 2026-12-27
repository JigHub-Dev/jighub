package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/usos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/buscar/simbolos`: dónde está definido un nombre, en todos los proyectos en los que está quien mira (internal/usos,
// docs/diseno/SIMBOLOS.md). Pide sesión y gasta como una búsqueda.

func (s *Server) globalSymbols(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	after := q.Get("desde")
	vm := vcodigo.GlobalSymbolsVM{Q: strings.TrimSpace(q.Get("q")), Prefix: q.Get("prefijo") == "1"}
	if k := q.Get("tipo"); slices.Contains(symbols.Kinds, k) {
		vm.Kind = k
	}
	for _, k := range symbols.Kinds {
		vm.Kinds = append(vm.Kinds, vcodigo.SymKindOption{Value: k, Label: symKindLabelIn(ctx, k), Selected: k == vm.Kind})
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.CodigoBuscaFindDefs.T(ctx), vbase.Crumb{Label: textos.CodigoBuscaSearch.T(ctx), Href: "/buscar"}, vbase.Crumb{Label: textos.CodigoBuscaDefinitions.T(ctx)})
	if vm.Q == "" {
		s.render(w, r, http.StatusOK, vcodigo.GlobalSymbolsPage(vm))
		return
	}
	in := usos.SymbolQuery{Text: vm.Q, Contains: !vm.Prefix, Range: codesearch.Range{After: after}}
	if vm.Kind != "" {
		in.Kinds = []string{vm.Kind}
	}
	res, err := usos.Search{Authz: s.authz, Q: s.q}.Symbols(ctx, actorOf(&u), in)
	codesearch.Leave(ctx) // ya no busca: quien lea despacio la página no retiene el hueco
	tope.Heavy.Yield(ctx, searchPageMemory)
	switch {
	case errors.Is(err, usos.ErrSymbolText):
		vm.Err = textos.CodigoBuscaTypeLetters.T(ctx)
	case errors.Is(err, codesearch.ErrBusy):
		vm.Err = textos.CodigoBuscaBusyHead.T(ctx) + " " + textos.CodigoBuscaWaitRetry.T(ctx)
	case errors.Is(err, codesearch.ErrQuota):
		vm.Err = textos.CodigoBuscaSpentHead.T(ctx) + " " + textos.CodigoBuscaWaitMinute.T(ctx)
	case err != nil:
		s.jigdFail(w, r, err)
		return
	default:
		s.indexPendingSymbols(ctx, res.Index)
		vm = globalSymbolsResult(ctx, vm, res, after)
	}
	s.render(w, r, http.StatusOK, vcodigo.GlobalSymbolsPage(vm))
}

func (s *Server) indexPendingSymbols(ctx context.Context, pending []usos.Pending) {
	for _, x := range pending {
		s.enqueueSymbols(ctx, x.ID, x.Tx)
	}
}

// globalSymbolsResult pasa lo hallado a lo que se pinta.
func globalSymbolsResult(ctx context.Context, vm vcodigo.GlobalSymbolsVM, res usos.SymbolsFound, after string) vcodigo.GlobalSymbolsVM {
	vm.Done = true
	for _, h := range res.Hits {
		base := "/" + url.PathEscape(h.Org) + "/" + url.PathEscape(h.Slug)
		vm.Found = append(vm.Found, vcodigo.GlobalSymbolRow{Project: ui.FullName(h.Org, h.Slug), ProjectHref: base,
			Href: vbase.CodeLinks{Base: base, Tx: h.Tx}.PermaFile(h.Def.Path) + "#L" + strconv.Itoa(h.Def.Line),
			Path: h.Def.Path, Line: h.Def.Line, Kind: h.Def.Kind, KindLabel: symKindLabelIn(ctx, h.Def.Kind), Name: h.Def.Name,
			Scope: h.Def.Scope, Sig: h.Def.Sig})
	}
	for _, x := range res.Unsearched {
		vm.Skipped = append(vm.Skipped, vbase.GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Slug),
			SearchURL: "/" + url.PathEscape(x.Org) + "/" + url.PathEscape(x.Slug) + "/simbolos?q=" + url.QueryEscape(vm.Q), Why: x.WhyIn(ctx)})
	}
	// «No está» solo se afirma si se miró todo.
	complete := res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0
	switch {
	case len(vm.Found) > 0:
		vm.Headline = textos.CodigoBuscaNDefinitions.T(ctx, len(vm.Found))
	case complete:
		vm.Headline = textos.CodigoBuscaNoDefinitionMatches.T(ctx)
	default:
		vm.Headline = textos.CodigoBuscaNothingChecked.T(ctx)
	}
	if res.More {
		vm.Notes = append(vm.Notes, textos.CodigoBuscaSomeHadMore.T(ctx))
	}
	if res.Stopped != "" {
		vm.Notes = append(vm.Notes, textos.CodigoBuscaNotAllBatch.T(ctx))
	}
	base := url.Values{"q": {vm.Q}}
	if vm.Prefix {
		base.Set("prefijo", "1")
	}
	if vm.Kind != "" {
		base.Set("tipo", vm.Kind)
	}
	if after != "" {
		vm.FirstURL = "/buscar/simbolos?" + base.Encode()
	}
	if res.Next != "" {
		base.Set("desde", res.Next)
		vm.NextURL = "/buscar/simbolos?" + base.Encode()
	}
	return vm
}
