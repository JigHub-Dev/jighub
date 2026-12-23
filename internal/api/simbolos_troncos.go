package api

// Los símbolos de otro tronco (`?trunk=` en las rutas /symbols): mismas respuestas, con el índice hecho a petición en memoria
// (internal/symbols/troncos.go). El permiso se decide antes de preguntar a jig por el tronco.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/trunks"
)

// symbolTrunkName es el tronco pedido; "" es principal, que sigue por el índice de la base.
func symbolTrunkName(r *http.Request) string {
	t := strings.TrimSpace(r.URL.Query().Get("trunk"))
	if t == trunks.Principal {
		return ""
	}
	return t
}

type trunkSnap struct {
	p     store.Project
	trunk string
	tx    uint64
	fixed bool
}

// symbolTrunkAt es symbolAt en otro tronco. Con falso ya contestó.
func (a *API) symbolTrunkAt(w http.ResponseWriter, r *http.Request, c caller, trunk string) (trunkSnap, *http.Request, func(), bool) {
	var s trunkSnap
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return s, r, nil, false
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return s, r, nil, false
	}
	r, done, good := a.symbolGate(w, r, c)
	if !good {
		return s, r, nil, false
	}
	list, err := a.t.JD.Trunks(jigd.WithTrunk(r.Context(), ""), p.JigdProject)
	if err != nil {
		done()
		a.failJD(w, err)
		return s, r, nil, false
	}
	info, found := list.Find(trunk)
	switch {
	case !found:
		done()
		fail(w, http.StatusNotFound, "not_found", "No hay un tronco con ese nombre.")
		return s, r, nil, false
	case tx == 0:
		tx = info.Tip
	case tx > info.Tip:
		done()
		fail(w, http.StatusNotFound, "not_found", "Ese @N todavía no existe en ese tronco.")
		return s, r, nil, false
	}
	return trunkSnap{p: p, trunk: trunk, tx: tx, fixed: fixed}, r, done, true
}

// symbolTrunkIndex indexa lo que falte del tronco con el plazo de la petición. Con falso ya contestó.
func (a *API) symbolTrunkIndex(w http.ResponseWriter, ctx context.Context, c caller, s trunkSnap) (*symbols.TrunkIndex, bool) {
	budget := symbolsIndexBudget
	if c.actor.IsAnonymous() {
		budget = min(budget, codesearch.VisitorSearchTime)
	}
	// Lo que no da tiempo a leer queda para la petición siguiente; el plazo duro deja margen para listar el árbol.
	ctx, cancel := context.WithTimeout(ctx, 3*budget)
	defer cancel()
	ix, err := a.symbolService().Trunk(ctx, s.p, s.trunk, s.tx, budget)
	switch {
	case errors.Is(err, symbols.ErrTrunkBusy), errors.Is(err, context.DeadlineExceeded):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "El índice de ese tronco se está haciendo. Vuelve a intentarlo en unos segundos.")
		return nil, false
	case err != nil:
		a.failJD(w, err)
		return nil, false
	}
	return ix, true
}

func (a *API) symbolTrunkSearch(w http.ResponseWriter, r *http.Request, c caller, trunk string, query symbols.Query, limit int) {
	s, r, done, good := a.symbolTrunkAt(w, r, c, trunk)
	if !good {
		return
	}
	defer done()
	ix, good := a.symbolTrunkIndex(w, r.Context(), c, s)
	if !good {
		return
	}
	out := symbolSearchJSON{Trunk: s.trunk, Tx: s.tx, Query: query.Text, Symbols: []symbolJSON{}, Incomplete: ix.Partial, Index: ix.Cover}
	defs := ix.Search(query)
	if len(defs) > limit {
		out.More, defs = true, defs[:limit]
	}
	for _, d := range defs {
		out.Symbols = append(out.Symbols, symbolOf(d))
	}
	if s.fixed && !ix.Partial && ix.Cover.Missing == 0 {
		immutable(w, s.p)
	}
	ok(w, out)
}

func (a *API) symbolTrunkOutline(w http.ResponseWriter, r *http.Request, c caller, trunk, rel string) {
	s, r, done, good := a.symbolTrunkAt(w, r, c, trunk)
	if !good {
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(jigd.WithTrunk(r.Context(), s.trunk), 8*time.Second)
	defer cancel()
	info, err := a.t.JD.Cat(ctx, s.p.JigdProject, s.tx, rel)
	if jigd.IsNotFound(err) || err == nil && info.Kind == "dir" {
		fail(w, http.StatusNotFound, "not_found", "Ese archivo no existe en este @N.")
		return
	}
	if err != nil {
		a.failJD(w, err)
		return
	}
	lang := symbols.LangOf(rel)
	out := symbolOutlineJSON{Trunk: s.trunk, Path: rel, Tx: s.tx, Lang: lang, Symbols: []outlineSymbolJSON{}}
	if lang == "" {
		fail(w, http.StatusUnprocessableEntity, "unsupported", "Todavía no se entiende el lenguaje de ese archivo.")
		return
	}
	fs, err := a.symbolService().FileAt(ctx, s.p, s.trunk, rel, s.tx, info.Size)
	if err != nil {
		fail(w, http.StatusBadGateway, "server_error", "No se pudieron leer los símbolos de ese archivo.")
		return
	}
	if fs.Skip == symbols.SkipCut {
		out.Truncated = true
	} else {
		out.Skipped = fs.Skip
	}
	for _, sy := range fs.Symbols {
		out.Symbols = append(out.Symbols, outlineSymbolJSON{Name: sy.Name, Kind: sy.Kind, Line: sy.Line, Col: sy.Col, Scope: sy.Scope, Sig: sy.Sig})
	}
	if s.fixed {
		immutable(w, s.p)
	}
	ok(w, out)
}

func (a *API) symbolTrunkDefinition(w http.ResponseWriter, r *http.Request, c caller, trunk, name, from string) {
	s, r, done, good := a.symbolTrunkAt(w, r, c, trunk)
	if !good {
		return
	}
	defer done()
	ix, good := a.symbolTrunkIndex(w, r.Context(), c, s)
	if !good {
		return
	}
	ctx := r.Context()
	svc := a.symbolService()
	out := symbolDefinitionJSON{Trunk: s.trunk, Name: name, Tx: s.tx, Candidates: []symbolCandidateJSON{}, Incomplete: ix.Partial, Index: ix.Cover}
	defs := ix.Defs(name, symbolsMaxDefs+1)
	if len(defs) > symbolsMaxDefs {
		out.More, defs = true, defs[:symbolsMaxDefs]
	}
	fctx, fcancel := symbolBudget(jigd.WithTrunk(ctx, s.trunk), c)
	if rv, found := svc.RankFrom(fctx, s.p, s.tx, defs, from, symbolLine(r)); found { // from, leído del mismo tronco
		out.Receiver = receiverOf(rv)
	}
	fcancel()
	var refs symbols.Refs
	wantRefs := r.URL.Query().Get("references") != "false"
	if wantRefs {
		rctx, cancel := symbolBudget(ctx, c)
		defer cancel()
		var err error
		if refs, err = svc.TrunkReferences(rctx, s.p, ix, name, from, symbols.RefLimits{Files: symbolsRefFiles, PerFile: symbolsRefPerFile, Total: symbolsRefTotal}); err != nil {
			slog.WarnContext(ctx, "api: no se pudieron leer los usos", "proyecto", s.p.Slug, "error", err)
			refs = symbols.Refs{Failed: true}
		}
	}
	var txs []uint64
	for _, d := range defs {
		txs = append(txs, d.Tx)
	}
	for _, f := range refs.Files {
		txs = append(txs, f.Tx)
	}
	changes := svc.TrunkChanges(ctx, s.p, s.trunk, txs)
	lastChange := func(tx uint64) *symbolChangeJSON {
		ch, found := changes[tx]
		if !found {
			return nil
		}
		return symbolChange(&ch)
	}
	for _, d := range defs {
		out.Candidates = append(out.Candidates, symbolCandidateJSON{symbolJSON: symbolOf(d), Match: d.Match, LastChange: lastChange(d.Tx)})
	}
	if wantRefs {
		rj := &symbolRefsJSON{Files: []symbolRefFileJSON{}, Total: refs.Total, More: refs.MoreFiles || refs.Capped, Partial: refs.Failed}
		for _, f := range refs.Files {
			fj := symbolRefFileJSON{Path: f.Path, Count: f.Count, More: f.More, LastChange: lastChange(f.Tx), Lines: make([]symbolUseJSON, 0, len(f.Lines))}
			for _, l := range f.Lines {
				fj.Lines = append(fj.Lines, symbolUseJSON{Line: l.Line, Col: l.Col, Text: l.Text, Definition: l.IsDef})
			}
			rj.Files = append(rj.Files, fj)
		}
		out.References = rj
	}
	ok(w, out)
}
