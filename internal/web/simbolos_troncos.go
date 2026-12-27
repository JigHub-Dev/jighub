package web

// La página de símbolos de un tronco de versión: la misma que la de principal, con el índice hecho a petición en memoria
// (internal/symbols/troncos.go). Se llega con `?tronco=v1` o con `en=v1@12`.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/codesearch"
	"jighub/internal/highlight"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) symbolsTrunkPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, name string) {
	ctx := r.Context()
	info, found, err := s.trunkInfo(ctx, ref.Project, name)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if !found {
		s.noTrunk(w, r, name)
		return
	}
	tx := info.Tip
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("en")); raw != "" {
		_, n, tip, ok := parseTxRef(raw, name)
		switch {
		case !ok:
			s.fail(w, r, http.StatusBadRequest, textos.RevisionTroncoNoEsN.T(ctx), textos.RevisionTroncoEscribeN.T(ctx))
			return
		case tip:
		case n > info.Tip:
			s.fail(w, r, http.StatusNotFound, textos.RevisionTroncoEseNNoExiste.T(ctx, n), textos.RevisionTroncoElTroncoVaEn.T(ctx, name, info.Tip))
			return
		default:
			tx = n
		}
	}
	ctx, ref = inTrunk(ctx, ref, name)
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.RevisionTroncoSimbolos.T(ctx), vbase.Crumb{Label: textos.RevisionTroncoSimbolos.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	e := symEnv{ref: ref, tip: info.Tip, tx: tx, atTip: tx == info.Tip, links: vbase.CodeLinks{Base: ref.Base(), Trunk: name, Tx: tx}}
	text := strings.TrimPrefix(strings.TrimSpace(q.Get("q")), "#")
	if utf8.RuneCountInString(text) > 100 {
		text = string([]rune(text)[:100])
	}
	vm := vcodigo.SymbolsVM{Page: pg, Trunk: name, Base: ref.Base(), Q: text, Contains: q.Get("coincide") != "empieza", Tx: tx, Tip: e.tip, AtTip: e.atTip}
	query := symbols.Query{Text: text, Contains: vm.Contains, Limit: symSearchLimit + 1}
	kind, lang := q.Get("tipo"), q.Get("lenguaje")
	for _, k := range symbols.Kinds {
		vm.Kinds = append(vm.Kinds, vcodigo.SymOpt{Value: k, Label: symKindLabelIn(ctx, k), On: k == kind})
		if k == kind {
			query.Kinds = []string{k}
		}
	}
	for _, l := range symbols.Langs {
		vm.Langs = append(vm.Langs, vcodigo.SymOpt{Value: l, Label: symbols.LangLabel(l), On: l == lang})
		if l == lang {
			query.Langs = []string{l}
		}
	}
	vm.Filtered = len(query.Kinds) > 0 || len(query.Langs) > 0

	budget := symEnsureBudget
	if _, _, anon := tope.Who(ctx); anon {
		budget = min(budget, codesearch.VisitorSearchTime)
	}
	ictx, cancel := context.WithTimeout(ctx, 3*budget)
	defer cancel()
	ix, err := s.symService().Trunk(ictx, ref.Project, name, tx, budget)
	switch {
	case errors.Is(err, symbols.ErrTrunkBusy), errors.Is(err, context.DeadlineExceeded):
		w.Header().Set("Retry-After", "5")
		s.fail(w, r, http.StatusServiceUnavailable, textos.RevisionTroncoIndiceHaciendose.T(ctx), textos.RevisionTroncoRecargaSegundos.T(ctx))
		return
	case err != nil:
		s.jigdFail(w, r, err)
		return
	}
	vm.Cover, vm.Left, vm.Totals, vm.Partial = ix.Cover, ix.Cover.Missing, ix.Totals(), ix.Partial
	if text != "" {
		defs := ix.Search(query)
		if len(defs) > symSearchLimit {
			vm.More, defs = true, defs[:symSearchLimit]
		}
		vm.Rows = symInLang(ctx, e.rows(defs, ""))
		for _, d := range defs {
			if strings.EqualFold(d.Name, text) && (vm.Exact == "" || d.Name == text) {
				vm.Exact = d.Name
			}
		}
		if vm.Exact != "" {
			refs := s.symTrunkRefs(ctx, e, ix, vm.Exact)
			vm.Refs = &refs
		}
	}
	vm.Title = textos.RevisionTroncoSimbolosDe.T(ctx, name) + " · " + ref.Project.Name
	if text != "" {
		vm.Title = text + " · " + vm.Title
	}
	s.render(w, r, http.StatusOK, vcodigo.SymbolsPageView(vm))
}

// symTrunkLinkBudget es lo que la vista de un archivo espera por el índice de su tronco: si no llega, sale sin enlaces.
const symTrunkLinkBudget = 500 * time.Millisecond

// linkTrunkSymbols es linkSymbols en otro tronco. Indexar gasta lecturas de jig y memoria compartida: solo con sesión.
func (s *Server) linkTrunkSymbols(ctx context.Context, p store.Project, vm *vbase.FileVM, lines []string) []string {
	names := highlight.NameTokens(lines)
	if _, _, anon := tope.Who(ctx); anon || len(names) == 0 {
		vm.Syms = !anon
		return lines
	}
	trunk := vm.L.Trunk
	ictx, cancel := context.WithTimeout(ctx, 3*symTrunkLinkBudget)
	defer cancel()
	if vm.Kind == vbase.KindText {
		if f, err := s.symService().FileAt(ictx, p, trunk, vm.Path, vm.Ref.Tx, vm.Size); err == nil {
			vm.Ambitos = scopeLines(f.Symbols)
		}
	}
	ix, err := s.symService().Trunk(ictx, p, trunk, vm.Ref.Tx, symTrunkLinkBudget)
	if err != nil { // ocupado o árbol demasiado grande para llegar aquí: la página de símbolos del tronco lo termina
		vm.SymsPending = true
		return lines
	}
	vm.SymsPending = ix.Cover.Missing > 0
	known := ix.Known(names)
	if len(known) == 0 {
		return lines
	}
	base := vm.L.Base
	tail := "&tronco=" + vcodigo.EscQuery(trunk) + "&en=" + vcodigo.EscQuery(vbase.RefSeg(trunk, vm.Ref.Tx))
	out, _ := highlight.LinkNames(lines, known, func(name string) string { return base + "/simbolos?q=" + vcodigo.EscQuery(name) + tail })
	return out
}

// symTrunkPanel resuelve el `en` del panel («v1@12» o la punta) y su índice. Si algo falta responde y devuelve false.
func (s *Server) symTrunkPanel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, name string) (context.Context, symEnv, *symbols.TrunkIndex, bool) {
	ctx := r.Context()
	info, found, err := s.trunkInfo(ctx, ref.Project, name)
	if err != nil {
		s.jigdFail(w, r, err)
		return ctx, symEnv{}, nil, false
	}
	if !found {
		s.noTrunk(w, r, name)
		return ctx, symEnv{}, nil, false
	}
	tx := info.Tip
	if raw := strings.TrimSpace(r.URL.Query().Get("en")); raw != "" {
		_, n, tip, ok := parseTxRef(raw, name)
		if !ok || !tip && n > info.Tip {
			s.fail(w, r, http.StatusBadRequest, textos.RevisionTroncoNoEsNDe.T(ctx, name), textos.RevisionTroncoVaEn.T(ctx, info.Tip))
			return ctx, symEnv{}, nil, false
		}
		if !tip {
			tx = n
		}
	}
	ctx, ref = inTrunk(ctx, ref, name)
	e := symEnv{ref: ref, tip: info.Tip, tx: tx, atTip: tx == info.Tip, links: vbase.CodeLinks{Base: ref.Base(), Trunk: name, Tx: tx}}
	budget := symEnsureBudget
	if _, _, anon := tope.Who(ctx); anon {
		budget = min(budget, codesearch.VisitorSearchTime)
	}
	ictx, cancel := context.WithTimeout(ctx, 3*budget)
	defer cancel()
	ix, err := s.symService().Trunk(ictx, ref.Project, name, tx, budget)
	switch {
	case errors.Is(err, symbols.ErrTrunkBusy), errors.Is(err, context.DeadlineExceeded):
		w.Header().Set("Retry-After", "5")
		s.fail(w, r, http.StatusServiceUnavailable, textos.RevisionTroncoIndiceHaciendose.T(ctx), textos.RevisionTroncoRecargaSegundos.T(ctx))
		return ctx, e, nil, false
	case err != nil:
		s.jigdFail(w, r, err)
		return ctx, e, nil, false
	}
	return ctx, e, ix, true
}

// symbolsTrunkDefs es «Definiciones de X» en otro tronco.
func (s *Server) symbolsTrunkDefs(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, trunk string) {
	name := r.URL.Query().Get("nombre")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, textos.RevisionTroncoNoIdentificador.T(r.Context()), textos.RevisionTroncoSimbolosSon.T(r.Context()))
		return
	}
	ctx, e, ix, ok := s.symTrunkPanel(w, r, ref, trunk)
	if !ok {
		return
	}
	here, _ := cleanPath(r.URL.Query().Get("desde"))
	defs := ix.Defs(name, symMaxDefs+1)
	vm := vcodigo.SymDefsVM{Name: name, Left: ix.Cover.Missing, At: e.tx, Base: ref.Base(), AtTip: e.atTip}
	if len(defs) > symMaxDefs {
		vm.More, defs = true, defs[:symMaxDefs]
	}
	fctx, stop := symDeadline(ctx) // ctx ya es el del tronco: las importaciones se leen de él
	line := 0
	if here != "" {
		line, _ = strconv.Atoi(r.URL.Query().Get("linea"))
	}
	vm.Recv, _ = s.symService().RankFrom(fctx, ref.Project, e.tx, defs, symNear(r, here), line)
	stop()
	txs := make([]uint64, len(defs))
	for i, d := range defs {
		txs[i] = d.Tx
	}
	changes := s.symService().TrunkChanges(ctx, ref.Project, trunk, txs)
	vm.Rows = symInLang(ctx, e.rows(defs, here))
	for i := range vm.Rows {
		if c, ok := changes[defs[i].Tx]; ok {
			vm.Rows[i].Why = e.why(c)
		}
	}
	s.finishDefWhys(ctx, ref.Project.ID, vm.Rows)
	q := "nombre=" + vcodigo.EscQuery(name) + "&en=" + vcodigo.EscQuery(vbase.RefSeg(trunk, e.tx))
	if here != "" {
		q += "&desde=" + vcodigo.EscQuery(here)
	}
	vm.RefsURL = ref.Base() + "/simbolos/referencias?" + q
	vm.SymURL = ref.Base() + "/simbolos?q=" + vcodigo.EscQuery(name) + "&tronco=" + vcodigo.EscQuery(trunk) + "&en=" + vcodigo.EscQuery(vbase.RefSeg(trunk, e.tx))
	s.render(w, r, http.StatusOK, vcodigo.SymDefsFragment(vm))
}

// symbolsTrunkRefsPanel es «Referencias» del panel en otro tronco.
func (s *Server) symbolsTrunkRefsPanel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, trunk string) {
	name := r.URL.Query().Get("nombre")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, textos.RevisionTroncoNoIdentificador.T(r.Context()), textos.RevisionTroncoSimbolosSon.T(r.Context()))
		return
	}
	ctx, e, ix, ok := s.symTrunkPanel(w, r, ref, trunk)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.SymRefsFragment(s.symTrunkRefs(ctx, e, ix, name)))
}

// symbolsTrunkOutline es el esquema de un archivo en otro tronco: se lee solo ese archivo.
func (s *Server) symbolsTrunkOutline(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, trunk, rel string, tx uint64, hasRef bool) {
	info, found, err := s.trunkInfo(r.Context(), ref.Project, trunk)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if !found {
		s.noTrunk(w, r, trunk)
		return
	}
	if !hasRef || tx > info.Tip {
		tx = info.Tip
	}
	ctx, ref := inTrunk(r.Context(), ref, trunk)
	vm := vcodigo.SymOutlineVM{Path: rel, Lang: symbols.LangOf(rel)}
	vm.Known = vm.Lang != ""
	if vm.Known {
		file, err := s.catMemo(ctx, ref.Project, tx, rel)
		var syms symbols.FileSymbols
		if err == nil {
			syms, err = s.symService().FileAt(ctx, ref.Project, trunk, rel, tx, file.Size)
		}
		if err != nil {
			vm.Err = textos.RevisionTroncoNoLeerSimbolos.T(ctx)
		}
		vm.Skip = syms.Skip
		vm.Imports = s.outlineImports(ctx, ref.Project, vbase.CodeLinks{Base: ref.Base(), Trunk: trunk, Tx: tx}, rel)
		for _, sy := range syms.Symbols {
			vm.Rows = append(vm.Rows, vcodigo.SymOutlineRow{Name: sy.Name, Kind: sy.Kind, KindLabel: symKindLabelIn(ctx, sy.Kind), Line: sy.Line, Scope: sy.Scope, Sig: sy.Sig,
				CallsURL: symCallsURL(ref.Base(), trunk, tx, sy.Name, sy.Kind, rel, sy.Line)})
		}
	}
	s.render(w, r, http.StatusOK, vcodigo.SymOutlineFragment(vm))
}

// symTrunkRefs es symRefs en un tronco de versión: la ficha de cada cambio la da jig.
func (s *Server) symTrunkRefs(ctx context.Context, e symEnv, ix *symbols.TrunkIndex, name string) vcodigo.SymRefsVM {
	p := e.ref.Project
	vm := vcodigo.SymRefsVM{Name: name, At: e.tx, TextURL: e.ref.Base() + "/buscar?modo=texto&pal=1&q=" + vcodigo.EscQuery(name) + "&en=" + vcodigo.EscQuery(vbase.RefSeg(ix.Trunk, e.tx))}
	svc := s.symService()
	dctx, cancel := symDeadline(ctx)
	defer cancel()
	refs, err := svc.TrunkReferences(dctx, p, ix, name, "", symbols.RefLimits{Files: symMaxRefFiles, PerFile: symMaxPerFile, Total: symMaxRefTotal})
	if err != nil {
		vm.Err = textos.RevisionTroncoNoLeerReferencias.T(ctx)
		return vm
	}
	vm.Total, vm.MoreFiles, vm.Capped = refs.Total, refs.MoreFiles, refs.Capped
	txs := make([]uint64, len(refs.Files))
	for i, f := range refs.Files {
		txs[i] = f.Tx
	}
	changes := svc.TrunkChanges(ctx, p, ix.Trunk, txs)
	for _, f := range refs.Files {
		fv := vcodigo.SymRefFileVM{Path: f.Path, Href: e.links.PermaFile(f.Path), Count: f.Count, More: f.More}
		if c, ok := changes[f.Tx]; ok {
			fv.Why = e.why(c)
		}
		for _, o := range f.Lines {
			fv.Occ = append(fv.Occ, vbase.SymOccVM{Line: o.Line, Text: o.Text, Href: fv.Href + "#L" + strconv.Itoa(o.Line), IsDef: o.IsDef})
		}
		vm.Files = append(vm.Files, fv)
	}
	s.finishRefWhys(ctx, p.ID, vm.Files)
	if refs.Failed && len(vm.Files) == 0 {
		vm.Err = textos.RevisionTroncoNoLeerApariciones.T(ctx)
	}
	return vm
}
