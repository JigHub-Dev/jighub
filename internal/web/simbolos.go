package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/highlight"
	"jighub/internal/jobs"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
)

// Navegación de símbolos: esquema de un archivo, ir a la definición de un nombre, referencias y búsqueda de símbolos por nombre.
//
// El índice (internal/symbols) es por versión de archivo; para un @N se usa la última versión de cada ruta. Lo llena el trabajo
// `index_symbols` de River tras refrescar el índice de rutas; si una página pide un @N que aún no está cubierto, indexa al vuelo con
// tope y avisa de lo que falta. Las referencias salen de las palabras guardadas por archivo (índice invertido) y del contenido leído
// de jig solo para los archivos que la contienen. Rodeo fácil de quitar si jig llega a ofrecer una operación de referencias o una
// búsqueda exacta con trigramas (docs/PETICIONES-A-JIG.md).

func (s *Server) routesSimbolos(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/simbolos", s.symGate(s.project(s.symbolsPage)))
	p.HandleFunc("GET /{org}/{proj}/simbolos/archivo/{path...}", s.symGate(s.project(s.symbolsOutline)))
	p.HandleFunc("GET /{org}/{proj}/simbolos/definiciones", s.symGate(s.project(s.symbolsDefs)))
	p.HandleFunc("GET /{org}/{proj}/simbolos/referencias", s.symGate(s.project(s.symbolsRefs)))
	p.HandleFunc("GET /{org}/{proj}/simbolos/nombres", s.symGate(s.project(s.symbolsNames)))
	p.HandleFunc("GET /{org}/{proj}/simbolos/llamadas", s.symGate(s.project(s.symbolsCalls))) // simbolos_llamadas.go
}

// symGate es la memoria de una consulta de símbolos. Sin sesión hace la misma cola que la búsqueda de texto (una por
// dirección y con su fondo de memoria), también la página sin nada que buscar, que puede indexar al vuelo.
func (s *Server) symGate(next http.Handler) http.HandlerFunc {
	heavy := s.heavy(fixed(symbolsMemory), next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, anon := tope.Who(r.Context()); anon {
			s.visitorSearch(w, r, next)
			return
		}
		heavy(w, r)
	}
}

func (s *Server) symService() *symbols.Service { return &symbols.Service{Q: s.q, JD: s.jd} }

const (
	symMaxDefs      = 60
	symMaxRefFiles  = 60
	symMaxPerFile   = 20
	symMaxRefTotal  = 400
	symSearchLimit  = 100
	symEnsureFiles  = 80
	symEnsureBudget = 4 * time.Second
	symbolsMemory   = 32 << 20 // leer y analizar unos pocos archivos de 1 MiB a la vez
)

var symKindLabels = map[string]string{
	symbols.KindFunc: "función", symbols.KindMethod: "método", symbols.KindType: "tipo", symbols.KindStruct: "struct",
	symbols.KindInterface: "interfaz", symbols.KindClass: "clase", symbols.KindEnum: "enumeración", symbols.KindTrait: "trait",
	symbols.KindConst: "constante", symbols.KindVar: "variable", symbols.KindModule: "módulo", symbols.KindMacro: "macro", symbols.KindTempl: "plantilla",
}

func symKindLabel(k string) string {
	if l, ok := symKindLabels[k]; ok {
		return l
	}
	return k
}

// SymRow es una definición lista para mostrar.
type SymRow struct {
	Name      string
	Kind      string
	KindLabel string
	Lang      string
	LangLabel string
	Path      string
	Line      int
	Scope     string
	Sig       string
	Href      string
	Why       *SymWhy // último cambio que escribió la definición (solo en el panel)
	UsesURL   string  // sus usos en otros proyectos ("" sin sesión o si el lenguaje no se analiza)
	Match     string  // elegida por el tipo del valor: symbols.MatchSure, symbols.MatchPossible o ""
	CallsURL  string  // quién la llama y a qué llama ("" si no es algo que se llame)
}

// symEnv reúne lo que comparten las rutas de símbolos: el proyecto y el @N que se mira.
type symEnv struct {
	ref   ProjectRef
	tip   uint64
	tx    uint64
	atTip bool
	links codeLinks
}

// symFor resuelve el @N de `en` (vacío es la punta). Si el @N no existe responde con el error y devuelve false.
func (s *Server) symFor(w http.ResponseWriter, r *http.Request, ref ProjectRef) (symEnv, bool) {
	st, err := s.loadStatus(r.Context(), ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return symEnv{}, false
	}
	e := symEnv{ref: ref, tip: st.Tip, tx: st.Tip, atTip: true}
	if raw := strings.TrimSpace(r.URL.Query().Get("en")); raw != "" && !strings.EqualFold(raw, "punta") {
		n, ok := parseJump(raw)
		if !ok {
			s.fail(w, r, http.StatusBadRequest, "Eso no es un @N", "Escribe el número de un cambio, por ejemplo @35.")
			return symEnv{}, false
		}
		if n > st.Tip {
			s.fail(w, r, http.StatusNotFound, "Ese @"+strconv.FormatUint(n, 10)+" todavía no existe", "El tronco va en @"+strconv.FormatUint(st.Tip, 10)+".")
			return symEnv{}, false
		}
		e.tx, e.atTip = n, n == st.Tip
	}
	e.links = codeLinks{Base: ref.Base(), Tx: e.tx}
	return e, true
}

// symEnsure deja el índice de símbolos cubriendo @tx hasta donde el tope permite. Devuelve cuántos archivos faltan y si el índice de
// rutas ya llega a ese @N.
func (s *Server) symEnsure(ctx context.Context, p store.Project, tx uint64, maxFiles int) (left int, pathsOK bool) {
	pathsOK = s.ensurePaths(ctx, p, tx)
	// Contar lo que falta recorre todas las versiones de todas las rutas. Un @N indexado entero ya no cambia: se recuerda.
	done := fmt.Sprintf("symdone:%s:%d", jigKey(p), tx)
	if _, ok := peek[bool](s.cache, done); ok {
		return 0, pathsOK
	}
	svc := s.symService()
	left, err := svc.MissingCount(ctx, p, tx)
	if err == nil && left == 0 && pathsOK {
		_, _ = memo(s.cache, done, forever, func() (bool, error) { return true, nil })
	}
	if err != nil || left == 0 || maxFiles <= 0 {
		return left, pathsOK
	}
	v, _, _ := s.cache.sf.Do(fmt.Sprintf("symidx:%s:%d", jigKey(p), tx), func() (any, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), symEnsureBudget+3*time.Second)
		defer cancel()
		_, rem, err := svc.IndexUpTo(cctx, p, tx, maxFiles, symEnsureBudget)
		if err != nil {
			return left, err
		}
		return rem, nil
	})
	if rem, ok := v.(int); ok {
		left = rem
	}
	if left > 0 && s.jobs != nil {
		_ = jobs.EnqueueSymbols(ctx, s.jobs, p.ID, tx)
	}
	return left, pathsOK
}

// symRows convierte definiciones en filas con su enlace permanente. Con `here` (ruta del archivo que se está mirando) las del mismo
// archivo enlazan a la línea de la misma página.
func (e symEnv) rows(defs []symbols.Def, here string) []SymRow {
	out := make([]SymRow, 0, len(defs))
	for _, d := range defs {
		href := e.links.PermaFile(d.Path) + "#L" + strconv.Itoa(d.Line)
		if here != "" && d.Path == here {
			href = "#L" + strconv.Itoa(d.Line)
		}
		out = append(out, SymRow{Name: d.Name, Kind: d.Kind, KindLabel: symKindLabel(d.Kind), Lang: d.Lang, LangLabel: symbols.LangLabel(d.Lang),
			Path: d.Path, Line: d.Line, Scope: d.Scope, Sig: d.Sig, Href: href, Match: d.Match,
			CallsURL: symCallsURL(e.ref.Base(), e.links.Trunk, e.tx, d.Name, d.Kind, d.Path, d.Line)})
	}
	return out
}

// ---------- definiciones ----------

// SymDefsVM es el contenido del panel «Definiciones de X».
type SymDefsVM struct {
	Name    string
	Rows    []SymRow
	More    bool
	Left    int  // archivos del @N que aún no están indexados
	Paths   bool // el índice de rutas todavía no llega a este @N
	RefsURL string
	At      uint64
	Base    string
	AtTip   bool
	SymURL  string
	OutURL  string           // su definición en otros proyectos, si el archivo que se mira lo importa de fuera
	Recv    symbols.Receiver // el valor sobre el que se llama, si se sabe su tipo y alguna candidata es de él
}

func (s *Server) symbolsDefs(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if otro := s.otroTronco(r, ref.Project, r.URL.Query().Get("en")); otro != "" {
		s.symbolsTrunkDefs(w, r, ref, otro) // simbolos_troncos.go
		return
	}
	e, ok := s.symFor(w, r, ref)
	if !ok {
		return
	}
	name := r.URL.Query().Get("nombre")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, "Ese nombre no es un identificador", "Los símbolos son nombres de programa: letras, dígitos y guion bajo.")
		return
	}
	here, _ := cleanPath(r.URL.Query().Get("desde"))
	near := symNear(r, here)
	ctx := r.Context()
	left, pathsOK := s.symEnsure(ctx, ref.Project, e.tx, symEnsureFiles)
	fctx, stop := symDeadline(ctx)
	defer stop()
	defs, err := s.symService().Defs(fctx, ref.Project, e.tx, name, symMaxDefs+1)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el índice de símbolos", err.Error())
		return
	}
	vm := SymDefsVM{Name: name, Left: left, Paths: !pathsOK, At: e.tx, Base: ref.Base(), AtTip: e.atTip}
	if len(defs) > symMaxDefs {
		vm.More, defs = true, defs[:symMaxDefs]
	}
	line := 0
	if here != "" { // en un diff la línea no es la del archivo
		line, _ = strconv.Atoi(r.URL.Query().Get("linea"))
	}
	// candidatas: se ordenan por cercanía y por el tipo del valor, y se enseñan todas
	vm.Recv, _ = s.symService().RankFrom(fctx, ref.Project, e.tx, defs, near, line)
	dctx, cancel := symDeadline(ctx)
	defer cancel()
	why := s.symService().Why(dctx, ref.Project, defs)
	vm.Rows = withUses(e.rows(defs, here), ref, u)
	var motives []*string
	for i := range vm.Rows {
		if why[i] != nil {
			vm.Rows[i].Why = e.why(*why[i])
			motives = append(motives, &vm.Rows[i].Why.Motive)
		}
	}
	s.titleMotives(ctx, ref.Project.ID, motives...)
	q := url.Values{"nombre": {name}, "en": {at(e.tx)}}
	if here != "" {
		q.Set("desde", here)
	}
	if near != here {
		q.Set("cerca", near)
	}
	vm.RefsURL = ref.Base() + "/simbolos/referencias?" + q.Encode()
	vm.SymURL = ref.Base() + "/simbolos?q=" + url.QueryEscape(name) + "&en=" + at(e.tx)
	if u != nil && s.importedFromOutside(ctx, ref.Project, e.tx, near, name) {
		vm.OutURL = symDefOutURL(ref, name, near, line, e.tx)
	}
	s.render(w, r, http.StatusOK, symDefsFragment(vm))
}

// ---------- referencias ----------

// SymOccVM es una aparición de una palabra.
type SymOccVM struct {
	Line  int
	Text  string
	Href  string
	IsDef bool
}

// SymRefFileVM agrupa las apariciones de un archivo.
type SymRefFileVM struct {
	Path  string
	Href  string
	Occ   []SymOccVM
	Count int
	More  int
	Why   *SymWhy // último cambio del archivo
}

// SymRefsVM es el contenido de «Referencias».
type SymRefsVM struct {
	Name      string
	Files     []SymRefFileVM
	Total     int
	MoreFiles bool
	Capped    bool
	At        uint64
	Paths     bool // el índice de rutas todavía no llega a este @N
	Err       string
	TextURL   string // la misma palabra en la búsqueda de texto exacto (cuenta también comentarios y cadenas)
}

func (s *Server) symbolsRefs(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if otro := s.otroTronco(r, ref.Project, r.URL.Query().Get("en")); otro != "" {
		s.symbolsTrunkRefsPanel(w, r, ref, otro) // simbolos_troncos.go
		return
	}
	e, ok := s.symFor(w, r, ref)
	if !ok {
		return
	}
	name := r.URL.Query().Get("nombre")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, "Ese nombre no es un identificador", "Los símbolos son nombres de programa: letras, dígitos y guion bajo.")
		return
	}
	here, _ := cleanPath(r.URL.Query().Get("desde"))
	vm := s.symRefs(r.Context(), e, name, here, symNear(r, here))
	s.render(w, r, http.StatusOK, symRefsFragment(vm))
}

// symNear es el archivo desde el que se pregunta, para ordenar: el que se mira (`desde`) o, en un diff, el de la línea
// pulsada (`cerca`).
func symNear(r *http.Request, here string) string {
	if here != "" {
		return here
	}
	near, _ := cleanPath(r.URL.Query().Get("cerca"))
	return near
}

// symDeadline acota lo que se lee de jig para una respuesta: una visita sin cuenta, lo mismo que en la búsqueda de texto.
func symDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	d := 8 * time.Second
	if _, _, anon := tope.Who(ctx); anon {
		d = codesearch.VisitorSearchTime
	}
	return context.WithTimeout(ctx, d)
}

// symRefs busca las apariciones de la palabra completa en el árbol de @N. Lo leído de cada versión se recuerda (es inmutable).
func (s *Server) symRefs(ctx context.Context, e symEnv, name, here, near string) SymRefsVM {
	p := e.ref.Project
	vm := SymRefsVM{Name: name, At: e.tx, TextURL: e.ref.Base() + "/buscar?modo=texto&pal=1&q=" + url.QueryEscape(name) + "&en=" + at(e.tx)}
	svc := s.symService()
	_, pathsOK := s.symEnsure(ctx, p, e.tx, symEnsureFiles)
	vm.Paths = !pathsOK
	dctx, cancel := symDeadline(ctx)
	defer cancel()
	refs, err := svc.References(dctx, p, e.tx, name, near, symbols.RefLimits{Files: symMaxRefFiles, PerFile: symMaxPerFile, Total: symMaxRefTotal},
		func(f symbols.RefFile) (symbols.Uses, error) {
			return memo(s.cache, fmt.Sprintf("symocc:%s:%d:%s:%s", jigKey(p), f.Tx, f.Path, name), forever, func() (symbols.Uses, error) {
				// la carga la esperan todos los que preguntan lo mismo: no lleva el plazo corto de quien llegó primero
				lctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
				defer stop()
				return svc.Occurrences(lctx, p, f, name)
			})
		})
	if err != nil {
		vm.Err = "No pudimos leer el índice de referencias."
		return vm
	}
	vm.Total, vm.MoreFiles, vm.Capped = refs.Total, refs.MoreFiles, refs.Capped
	txs := make([]uint64, len(refs.Files))
	for i, f := range refs.Files {
		txs[i] = f.Tx
	}
	changes, err := svc.Changes(ctx, p, txs)
	if err != nil {
		slog.WarnContext(ctx, "símbolos: usos sin su último cambio", "error", err)
	}
	for _, f := range refs.Files {
		fv := SymRefFileVM{Path: f.Path, Href: e.links.PermaFile(f.Path), Count: f.Count, More: f.More}
		if c, ok := changes[f.Tx]; ok {
			fv.Why = e.why(c)
		}
		for _, o := range f.Lines {
			href := fv.Href + "#L" + strconv.Itoa(o.Line)
			if here != "" && f.Path == here {
				href = "#L" + strconv.Itoa(o.Line)
			}
			fv.Occ = append(fv.Occ, SymOccVM{Line: o.Line, Text: o.Text, Href: href, IsDef: o.IsDef})
		}
		vm.Files = append(vm.Files, fv)
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.Files, func(f *SymRefFileVM) *string {
		if f.Why == nil {
			return new(string)
		}
		return &f.Why.Motive
	})...)
	if refs.Failed && len(vm.Files) == 0 {
		vm.Err = "No pudimos leer los archivos donde aparece. Vuelve a cargar en unos segundos."
	}
	return vm
}

// SymWhy es el último cambio de una definición (o de un archivo), listo para pintar.
type SymWhy struct {
	Tx        uint64
	Href      string
	Agent     string
	Human     string
	Motive    string
	At        time.Time
	WholeFile bool
}

func (e symEnv) why(c symbols.Change) *SymWhy {
	return &SymWhy{Tx: c.Tx, Href: e.ref.TxHref(c.Tx), Agent: c.Agent, Human: c.Human, Motive: c.Motive, At: c.At, WholeFile: c.WholeFile}
}

// ---------- nombres pulsables del diff ----------

// symNamesMax son los nombres distintos de un archivo por los que se pregunta.
const symNamesMax = 3000

// symbolsNames dice qué nombres de un archivo tienen definición en el proyecto: la isla del diff los hace pulsables. Sin el
// archivo (borrado en este @N, binario, otro lenguaje) la respuesta va vacía: no es un error.
func (s *Server) symbolsNames(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	e, ok := s.symFor(w, r, ref)
	if !ok {
		return
	}
	out := struct {
		Names []string `json:"names"`
		Lang  string   `json:"lang,omitempty"` // con él, la isla salta comentarios y cadenas
	}{Names: []string{}}
	rel, err := cleanPath(r.URL.Query().Get("ruta"))
	lang := symbols.LangOf(rel)
	ctx := r.Context()
	p := ref.Project
	if err != nil || rel == "" || lang == "" || !s.ensurePaths(ctx, p, e.tx) {
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	info, err := s.catMemo(ctx, p, e.tx, rel)
	if err != nil || info.Size > symbols.MaxBytes {
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	data, _, err := s.readMemo(ctx, p, e.tx, rel, symbols.MaxBytes, info.Hash, info.Size)
	if err != nil || symbols.Skip(rel, data) != "" {
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	out.Lang = lang
	names := symbols.WordsIn(lang, data)
	outside := map[string]bool{}
	if u != nil {
		for _, n := range s.externalNames(ctx, p, rel, e.tx, data) {
			outside[n] = true
		}
	}
	if len(names) > symNamesMax {
		names = names[:symNamesMax]
	}
	if s.jobs == nil {
		s.symEnsure(ctx, p, e.tx, symEnsureFiles)
	}
	s.kickSymbols(ctx, p, e.tx)
	known, err := s.symService().Known(ctx, p, e.tx, names)
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": "No pudimos leer el índice de símbolos."})
		return
	}
	for _, n := range names {
		if (known[n] || outside[n]) && symbols.ValidName(n) {
			out.Names = append(out.Names, n)
		}
	}
	s.writeJSON(w, http.StatusOK, out)
}

// ---------- esquema de un archivo ----------

// SymOutlineRow es una fila del esquema del archivo.
type SymOutlineRow struct {
	Name      string
	KindLabel string
	Kind      string
	Line      int
	Scope     string
	Sig       string
	CallsURL  string
}

// SymOutlineVM es el contenido del panel «Símbolos» de un archivo.
type SymOutlineVM struct {
	Path  string
	Rows  []SymOutlineRow
	Lang  string
	Skip  string // motivo por el que el archivo no se indexa
	Known bool   // el lenguaje se entiende
	Err   string
	// Imports son las importaciones que llevan a algo del proyecto.
	Imports []SymImportRow
}

func (s *Server) symbolsOutline(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	tx, hasRef, rel, ok := splitRef(r.PathValue("path"))
	if !ok {
		s.notFound(w, r)
		return
	}
	rel, err := cleanPath(rel)
	if err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	if otro := s.otroTronco(r, ref.Project); otro != "" {
		s.symbolsTrunkOutline(w, r, ref, otro, rel, tx, hasRef) // simbolos_troncos.go
		return
	}
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, st, tx, hasRef)
	if !ok {
		return
	}
	vm := SymOutlineVM{Path: rel, Lang: symbols.LangOf(rel)}
	vm.Known = vm.Lang != ""
	if !vm.Known {
		s.render(w, r, http.StatusOK, symOutlineFragment(vm))
		return
	}
	p := ref.Project
	if !s.ensurePaths(ctx, p, rf.Tx) { // con el índice atrasado saldría el esquema de una versión anterior
		vm.Err = "El índice de rutas todavía no llega a este @N. Prueba de nuevo en unos segundos."
		s.render(w, r, http.StatusOK, symOutlineFragment(vm))
		return
	}
	lt, err := s.q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: rel, Tx: int64(rf.Tx)})
	if err != nil || lt.Op == "delete" {
		vm.Err = "Ese archivo no existe en este @N."
		s.render(w, r, http.StatusOK, symOutlineFragment(vm))
		return
	}
	svc := s.symService()
	fs, err := svc.InFile(ctx, p, rel, uint64(lt.Tx))
	if err == nil && !fs.Indexed {
		if err = svc.IndexFile(ctx, p, rel, uint64(lt.Tx), lt.Size); err == nil {
			fs, err = svc.InFile(ctx, p, rel, uint64(lt.Tx))
		}
	}
	if err != nil {
		vm.Err = "No pudimos leer los símbolos de este archivo."
		s.render(w, r, http.StatusOK, symOutlineFragment(vm))
		return
	}
	vm.Skip = fs.Skip
	vm.Imports = s.outlineImports(ctx, p, codeLinks{Base: ref.Base(), Tx: rf.Tx}, rel)
	for _, sy := range fs.Symbols {
		vm.Rows = append(vm.Rows, SymOutlineRow{Name: sy.Name, Kind: sy.Kind, KindLabel: symKindLabel(sy.Kind), Line: sy.Line, Scope: sy.Scope, Sig: sy.Sig,
			CallsURL: symCallsURL(ref.Base(), "", rf.Tx, sy.Name, sy.Kind, rel, sy.Line)})
	}
	s.render(w, r, http.StatusOK, symOutlineFragment(vm))
}

// ---------- página de búsqueda de símbolos ----------

// SymOpt es una opción de un filtro.
type SymOpt struct {
	Value string
	Label string
	On    bool
}

// SymbolsVM es el dato de la página /simbolos.
type SymbolsVM struct {
	Page
	Base     string
	Q        string
	Contains bool
	Tx       uint64
	Tip      uint64
	AtTip    bool
	Rows     []SymRow
	More     bool
	Exact    string // nombre que coincide exactamente con la consulta y tiene definiciones
	Refs     *SymRefsVM
	Trunk    string // el tronco de versión que se mira; "" es principal
	Partial  bool   // en otro tronco, árbol tan grande que quedaron carpetas sin listar
	Totals   symbols.Totals
	Left     int
	Paths    bool
	Kinds    []SymOpt
	Langs    []SymOpt
	Filtered bool
	Cover    symbols.Coverage // lo que se saltó o quedó fuera: se dice
}

func (s *Server) symbolsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if otro := s.otroTronco(r, ref.Project, r.URL.Query().Get("en")); otro != "" {
		s.symbolsTrunkPage(w, r, ref, u, otro) // simbolos_troncos.go
		return
	}
	e, ok := s.symFor(w, r, ref)
	if !ok {
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Símbolos", Crumb{Label: "Símbolos"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	q := r.URL.Query()
	text := strings.TrimPrefix(strings.TrimSpace(q.Get("q")), "#")
	if utf8.RuneCountInString(text) > 100 {
		text = string([]rune(text)[:100])
	}
	vm := SymbolsVM{Page: pg, Base: ref.Base(), Q: text, Contains: q.Get("coincide") != "empieza", Tx: e.tx, Tip: e.tip, AtTip: e.atTip}
	kind, lang := q.Get("tipo"), q.Get("lenguaje")
	var kinds, langs []string
	for _, k := range symbols.Kinds {
		vm.Kinds = append(vm.Kinds, SymOpt{Value: k, Label: symKindLabel(k), On: k == kind})
		if k == kind {
			kinds = []string{k}
		}
	}
	for _, l := range symbols.Langs {
		vm.Langs = append(vm.Langs, SymOpt{Value: l, Label: symbols.LangLabel(l), On: l == lang})
		if l == lang {
			langs = []string{l}
		}
	}
	vm.Filtered = len(kinds) > 0 || len(langs) > 0
	vm.Left, vm.Paths = 0, false
	left, pathsOK := s.symEnsure(ctx, ref.Project, e.tx, symEnsureFiles)
	vm.Left, vm.Paths = left, !pathsOK
	svc := s.symService()
	cover := func() (symbols.Coverage, error) { return svc.CoverageAt(ctx, ref.Project, e.tx) }
	if left == 0 && pathsOK {
		vm.Cover, _ = memo(s.cache, fmt.Sprintf("symcov:%s:%d", jigKey(ref.Project), e.tx), 5*time.Minute, cover)
	} else {
		vm.Cover, _ = cover()
	}
	// Contar todas las definiciones cuesta ~100 ms en un proyecto grande: con el índice completo, un @N ya no cambia.
	totals := func() (symbols.Totals, error) { return svc.TotalsAt(ctx, ref.Project, e.tx) }
	if left == 0 && pathsOK {
		vm.Totals, _ = memo(s.cache, fmt.Sprintf("symtot:%s:%d", jigKey(ref.Project), e.tx), forever, totals)
	} else {
		vm.Totals, _ = totals()
	}
	if text != "" {
		dctx, cancel := symDeadline(ctx)
		defer cancel()
		defs, err := svc.Search(dctx, ref.Project, e.tx, symbols.Query{Text: text, Contains: vm.Contains, Kinds: kinds, Langs: langs, Limit: symSearchLimit + 1})
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar símbolos", err.Error())
			return
		}
		if len(defs) > symSearchLimit {
			vm.More, defs = true, defs[:symSearchLimit]
		}
		vm.Rows = withUses(e.rows(defs, ""), ref, u)
		for _, d := range defs {
			if strings.EqualFold(d.Name, text) && (vm.Exact == "" || d.Name == text) {
				vm.Exact = d.Name
			}
		}
		if vm.Exact != "" {
			refs := s.symRefs(ctx, e, vm.Exact, "", "")
			vm.Refs = &refs
		}
	}
	vm.Title = "Símbolos · " + ref.Project.Name
	if text != "" {
		vm.Title = text + " · Símbolos · " + ref.Project.Name
	}
	s.render(w, r, http.StatusOK, symbolsPageView(vm))
}

// ---------- paleta ----------

// paletteSymbols devuelve los símbolos de la punta cuyo nombre contiene el texto, para el grupo «Símbolos» de la paleta.
func (s *Server) paletteSymbols(ctx context.Context, ref ProjectRef, st Status, text string) []PaletteItem {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) < 2 || strings.ContainsAny(text, " \t:\"") {
		return nil
	}
	defs, err := s.symService().Search(ctx, ref.Project, st.Tip, symbols.Query{Text: text, Contains: true, Limit: 6})
	if err != nil {
		return nil
	}
	l := codeLinks{Base: ref.Base(), Tx: st.Tip}
	var items []PaletteItem
	for _, d := range defs {
		sub := symKindLabel(d.Kind) + " · " + path.Base(d.Path) + ":" + strconv.Itoa(d.Line)
		if d.Scope != "" {
			sub = symKindLabel(d.Kind) + " de " + d.Scope + " · " + path.Base(d.Path) + ":" + strconv.Itoa(d.Line)
		}
		items = append(items, PaletteItem{T: d.Name, S: sub, H: l.PermaFile(d.Path) + "#L" + strconv.Itoa(d.Line), I: "code", M: true})
	}
	return items
}

// ---------- vista de archivo: identificadores clicables ----------

// maxScopes son los comienzos que se mandan a la página para el encabezado fijo.
const maxScopes = 1000

// scopeLines son las líneas, en orden y separadas por espacios, donde empieza algo con cuerpo (función, tipo, clase…). Dónde
// acaba cada uno lo saca la página del sangrado (web/src/js/cabecera-fija.js).
func scopeLines(syms []symbols.Symbol) string {
	var lines []int
	for _, sy := range syms {
		switch sy.Kind {
		case symbols.KindFunc, symbols.KindMethod, symbols.KindTempl, symbols.KindType, symbols.KindStruct, symbols.KindInterface,
			symbols.KindClass, symbols.KindTrait, symbols.KindEnum, symbols.KindModule:
			lines = append(lines, sy.Line)
		}
	}
	slices.Sort(lines)
	lines = slices.Compact(lines)
	var out []byte
	for i, n := range lines[:min(len(lines), maxScopes)] {
		if i > 0 {
			out = append(out, ' ')
		}
		out = strconv.AppendInt(out, int64(n), 10)
	}
	return string(out)
}

// linkSymbols marca en el código resaltado los nombres que tienen definición en el proyecto, para poder hacer clic en ellos.
// Si la versión del archivo aún no está en el índice, la indexa con el texto que ya se tiene.
func (s *Server) linkSymbols(ctx context.Context, p store.Project, vm *FileVM, data []byte, lines []string) []string {
	lang := symbols.LangOf(vm.Path)
	if lang == "" {
		return lines
	}
	if vm.L.Trunk != "" {
		return s.linkTrunkSymbols(ctx, p, vm, lines) // simbolos_troncos.go: el índice de principal no vale
	}
	svc := s.symService()
	if vm.Version > 0 && vm.Kind == KindText {
		f, err := svc.InFile(ctx, p, vm.Path, vm.Version)
		if err == nil && !f.Indexed && svc.IndexContent(ctx, p, vm.Path, vm.Version, data) == nil {
			f, err = svc.InFile(ctx, p, vm.Path, vm.Version)
		}
		if err == nil {
			vm.Ambitos = scopeLines(f.Symbols)
		}
	}
	names := highlight.NameTokens(lines)
	if len(names) == 0 {
		return lines
	}
	if s.jobs == nil { // sin cola de trabajos (pruebas, instalaciones mínimas) se indexa lo que falte en la propia petición, con tope
		s.symEnsure(ctx, p, vm.Ref.Tx, symEnsureFiles)
	}
	// Recién importado solo se enlazan los nombres de este archivo, y se dice. Contar lo que falta recorre el índice de rutas:
	// va con tope (si no llega, la página no dice nada) y, entero el @N, no se vuelve a contar.
	cctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	left, pathsOK := s.symEnsure(cctx, p, vm.Ref.Tx, 0)
	cancel()
	vm.SymsPending = left > 0 || !pathsOK
	known, err := svc.Known(ctx, p, vm.Ref.Tx, names)
	if err != nil {
		s.kickSymbols(ctx, p, vm.Ref.Tx)
		return lines
	}
	// Lo que el archivo importa de fuera también se pulsa, aunque aquí no se defina: lleva a su definición en otro proyecto.
	linked := map[string]bool{}
	for n := range known {
		linked[n] = known[n]
	}
	for _, n := range s.externalNames(ctx, p, vm.Path, vm.Ref.Tx, data) {
		linked[n] = true
	}
	if len(linked) == 0 {
		s.kickSymbols(ctx, p, vm.Ref.Tx)
		return lines
	}
	base := vm.L.Base
	en := ""
	if !vm.Ref.AtTip {
		en = "&en=" + at(vm.Ref.Tx)
	}
	out, _ := highlight.LinkNames(lines, linked, func(name string) string {
		if !known[name] { // sin definición aquí: fuera (externalNames solo da nombres a quien tiene sesión)
			return "/buscar/definicion?" + url.Values{"proyecto": {strings.TrimPrefix(base, "/")}, "nombre": {name}, "ruta": {vm.Path},
				"en": {at(vm.Ref.Tx)}}.Encode()
		}
		return base + "/simbolos?q=" + url.QueryEscape(name) + en
	})
	s.kickSymbols(ctx, p, vm.Ref.Tx)
	return out
}

// enqueueSymbols deja a la cola lo que falte del índice de un @N (la API, que no tiene la cola).
func (s *Server) enqueueSymbols(ctx context.Context, projectID uuid.UUID, tx uint64) {
	if s.jobs != nil {
		_ = jobs.EnqueueSymbols(ctx, s.jobs, projectID, tx)
	}
}

// kickSymbols pide indexar en segundo plano lo que falte de @tx (una vez cada 30 s por proyecto y @N). Si falta algo lo mira el
// trabajo y no la página, que no puede esperar a contarlo en un proyecto grande.
func (s *Server) kickSymbols(ctx context.Context, p store.Project, tx uint64) {
	if s.jobs == nil {
		return
	}
	_, _ = memo(s.cache, fmt.Sprintf("symkick:%s:%d", jigKey(p), tx), 30*time.Second, func() (struct{}, error) {
		return struct{}{}, jobs.EnqueueSymbols(ctx, s.jobs, p.ID, tx)
	})
}
