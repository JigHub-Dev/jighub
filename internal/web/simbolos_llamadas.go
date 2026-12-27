package web

// Quién llama a una función y a qué llama (internal/symbols/jerarquia.go): una página por nivel, y cada entrada se despliega
// sobre sí misma. Sin JavaScript, cada nombre lleva a la página de su nivel.

import (
	"net/http"
	"net/url"
	"strconv"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// symCallsURL es la página de las llamadas de una definición; "" si no es algo que se llame.
func symCallsURL(base, trunk string, tx uint64, name, kind, path string, line int) string {
	switch kind {
	case symbols.KindFunc, symbols.KindMethod, symbols.KindMacro, symbols.KindTempl:
	default:
		return ""
	}
	q := url.Values{"nombre": {name}, "ruta": {path}, "linea": {strconv.Itoa(line)}, "en": {vbase.RefSeg(trunk, tx)}}
	return base + "/simbolos/llamadas?" + q.Encode()
}

func (s *Server) symbolsCalls(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	q := r.URL.Query()
	name := q.Get("nombre")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoBuscaNotIdentifier.T(r.Context()), textos.CodigoBuscaSymbolsAre.T(r.Context()))
		return
	}
	from, err := cleanPath(q.Get("ruta"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	line, _ := strconv.Atoi(q.Get("linea"))
	vm := vcodigo.SymCallsVM{Name: name, Callees: q.Get("sentido") == "a-que"}
	var e symEnv
	var source symbols.CallSource
	if otro := s.otroTronco(r, ref.Project, q.Get("en")); otro != "" {
		ctx, te, ix, ok := s.symTrunkPanel(w, r, ref, otro) // simbolos_troncos.go
		if !ok {
			return
		}
		e, r = te, r.WithContext(ctx)
		source = s.symService().TrunkCallSource(ref.Project, ix)
		vm.Left = ix.Cover.Missing
	} else {
		var ok bool
		if e, ok = s.symFor(w, r, ref); !ok {
			return
		}
		left, pathsOK := s.symEnsure(r.Context(), ref.Project, e.tx, symEnsureFiles)
		vm.Left, vm.Paths = left, !pathsOK
		complete := pathsOK && left == 0
		if complete {
			cover, err := s.symService().CoverageAt(r.Context(), ref.Project, e.tx)
			complete = err == nil && cover.Over == 0
		}
		source = s.symService().CallSource(ref.Project, e.tx, complete)
	}
	ctx := r.Context()
	cctx, cancel := symDeadline(ctx)
	defer cancel()
	graph, err := symbols.Calls(cctx, source, symbols.CallQuery{Name: name, Path: from, Line: line, Callees: vm.Callees})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoBuscaCannotReadIndex.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	trunk := e.links.Trunk
	vm.At = vbase.RefSeg(trunk, e.tx)
	vm.More, vm.Partial, vm.Outside = graph.More, graph.Partial, graph.Outside
	page := func(d symbols.Def, callees bool) string {
		out := symCallsURL(e.ref.Base(), trunk, e.tx, d.Name, d.Kind, d.Path, d.Line)
		if out == "" && d.Name != "" { // clases y structs donde construir es llamar
			out = symCallsURL(e.ref.Base(), trunk, e.tx, d.Name, symbols.KindFunc, d.Path, d.Line)
		}
		if out != "" && callees {
			out += "&sentido=a-que"
		}
		return out
	}
	row := func(d symbols.Def) vcodigo.SymRow {
		if d.Name == "" {
			return vcodigo.SymRow{Path: d.Path, Href: e.links.PermaFile(d.Path)}
		}
		return symInLang(ctx, e.rows([]symbols.Def{d}, ""))[0]
	}
	if graph.Target != nil {
		t := row(*graph.Target)
		vm.Target = &t
		vm.CallersURL, vm.CalleesURL = page(*graph.Target, false), page(*graph.Target, true)
	} else {
		for _, d := range graph.Candidates {
			vm.Candidates = append(vm.Candidates, vcodigo.SymCallChoice{Row: row(d), URL: page(d, vm.Callees)})
		}
	}
	for _, x := range graph.Entries {
		entry := vcodigo.SymCallEntry{Row: row(x.Def), Possible: x.Certainty != symbols.MatchSure, Why: symbols.WhyIn(r.Context(), x.Why), Count: x.Count}
		for _, d := range x.Others {
			entry.Others = append(entry.Others, row(d))
		}
		// Las líneas son del archivo que llama: el de la entrada o, preguntando a qué llama, el de la función preguntada.
		caller := x.Def.Path
		if vm.Callees && graph.Target != nil {
			caller = graph.Target.Path
		}
		for _, o := range x.Sites {
			entry.Sites = append(entry.Sites, vbase.SymOccVM{Line: o.Line, Text: o.Text, Href: e.links.PermaFile(caller) + "#L" + strconv.Itoa(o.Line)})
		}
		if entry.URL = page(x.Def, vm.Callees); entry.URL != "" {
			entry.PartURL = entry.URL + "&parte=1"
		}
		vm.Entries = append(vm.Entries, entry)
	}
	if q.Get("parte") == "1" {
		s.render(w, r, http.StatusOK, vcodigo.SymCallsList(vm))
		return
	}
	pg, err := s.projectPage(ctx, e.ref, u, "codigo", name+" · "+textos.CodigoBuscaCallsTitle.T(ctx),
		vbase.Crumb{Label: textos.CodigoBuscaSymbols.T(ctx), Href: e.ref.Base() + "/simbolos"}, vbase.Crumb{Label: name})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page = pg
	s.render(w, r, http.StatusOK, vcodigo.SymCallsPage(vm))
}
