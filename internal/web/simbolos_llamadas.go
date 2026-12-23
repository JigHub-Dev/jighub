package web

// Quién llama a una función y a qué llama (internal/symbols/jerarquia.go): una página por nivel, y cada entrada se despliega
// sobre sí misma. Sin JavaScript, cada nombre lleva a la página de su nivel.

import (
	"net/http"
	"net/url"
	"strconv"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

// symCallsURL es la página de las llamadas de una definición; "" si no es algo que se llame.
func symCallsURL(base, trunk string, tx uint64, name, kind, path string, line int) string {
	switch kind {
	case symbols.KindFunc, symbols.KindMethod, symbols.KindMacro, symbols.KindTempl:
	default:
		return ""
	}
	q := url.Values{"nombre": {name}, "ruta": {path}, "linea": {strconv.Itoa(line)}, "en": {refSeg(trunk, tx)}}
	return base + "/simbolos/llamadas?" + q.Encode()
}

// SymCallsVM es un nivel de la jerarquía.
type SymCallsVM struct {
	Page
	Name       string
	Callees    bool // a qué llama; sin él, quién la llama
	At         string
	Target     *SymRow
	Candidates []SymCallChoice // hay varias definiciones y no se ha dicho cuál
	Entries    []SymCallEntry
	Outside    []string
	More       bool
	Partial    bool
	Left       int
	Paths      bool // el índice de rutas todavía no llega a este @N
	CallersURL string
	CalleesURL string
}

// SymCallChoice es una definición entre varias del mismo nombre.
type SymCallChoice struct {
	Row SymRow
	URL string
}

// SymCallEntry es quien llama o a quien se llama.
type SymCallEntry struct {
	Row      SymRow // Name vacío: código fuera de una función
	Others   []SymRow
	Possible bool
	Why      string
	Count    int
	Sites    []SymOccVM
	URL      string // la página de su nivel; "" si no se puede seguir
	PartURL  string // lo que se pide al desplegarla
}

func (s *Server) symbolsCalls(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	q := r.URL.Query()
	name := q.Get("nombre")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, "Ese nombre no es un identificador", "Los símbolos son nombres de programa: letras, dígitos y guion bajo.")
		return
	}
	from, err := cleanPath(q.Get("ruta"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	line, _ := strconv.Atoi(q.Get("linea"))
	vm := SymCallsVM{Name: name, Callees: q.Get("sentido") == "a-que"}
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el índice de símbolos", err.Error())
		return
	}
	trunk := e.links.Trunk
	vm.At = refSeg(trunk, e.tx)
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
	row := func(d symbols.Def) SymRow {
		if d.Name == "" {
			return SymRow{Path: d.Path, Href: e.links.PermaFile(d.Path)}
		}
		return e.rows([]symbols.Def{d}, "")[0]
	}
	if graph.Target != nil {
		t := row(*graph.Target)
		vm.Target = &t
		vm.CallersURL, vm.CalleesURL = page(*graph.Target, false), page(*graph.Target, true)
	} else {
		for _, d := range graph.Candidates {
			vm.Candidates = append(vm.Candidates, SymCallChoice{Row: row(d), URL: page(d, vm.Callees)})
		}
	}
	for _, x := range graph.Entries {
		entry := SymCallEntry{Row: row(x.Def), Possible: x.Certainty != symbols.MatchSure, Why: x.Why, Count: x.Count}
		for _, d := range x.Others {
			entry.Others = append(entry.Others, row(d))
		}
		// Las líneas son del archivo que llama: el de la entrada o, preguntando a qué llama, el de la función preguntada.
		caller := x.Def.Path
		if vm.Callees && graph.Target != nil {
			caller = graph.Target.Path
		}
		for _, o := range x.Sites {
			entry.Sites = append(entry.Sites, SymOccVM{Line: o.Line, Text: o.Text, Href: e.links.PermaFile(caller) + "#L" + strconv.Itoa(o.Line)})
		}
		if entry.URL = page(x.Def, vm.Callees); entry.URL != "" {
			entry.PartURL = entry.URL + "&parte=1"
		}
		vm.Entries = append(vm.Entries, entry)
	}
	if q.Get("parte") == "1" {
		s.render(w, r, http.StatusOK, symCallsList(vm))
		return
	}
	pg, err := s.projectPage(ctx, e.ref, u, "codigo", name+" · Llamadas",
		Crumb{Label: "Símbolos", Href: e.ref.Base() + "/simbolos"}, Crumb{Label: name})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page = pg
	s.render(w, r, http.StatusOK, symCallsPage(vm))
}
