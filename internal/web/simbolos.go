package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"jighub/internal/highlight"
	"jighub/internal/jobs"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Navegación de símbolos: esquema de un archivo, ir a la definición de un nombre, referencias y búsqueda de símbolos por nombre.
//
// El índice (internal/symbols) es por versión de archivo; para un @N se usa la última versión de cada ruta. Lo llena el trabajo
// `index_symbols` de River tras refrescar el índice de rutas; si una página pide un @N que aún no está cubierto, indexa al vuelo con
// tope y avisa de lo que falta. Las referencias salen de las palabras guardadas por archivo (índice invertido) y del contenido leído
// de jig solo para los archivos que la contienen. Rodeo fácil de quitar si jig llega a ofrecer una operación de referencias o una
// búsqueda exacta con trigramas (docs/PETICIONES-A-JIG.md).

func (s *Server) routesSimbolos(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/simbolos", s.project(s.symbolsPage))
	p.HandleFunc("GET /{org}/{proj}/simbolos/archivo/{path...}", s.project(s.symbolsOutline))
	p.HandleFunc("GET /{org}/{proj}/simbolos/definiciones", s.project(s.symbolsDefs))
	p.HandleFunc("GET /{org}/{proj}/simbolos/referencias", s.project(s.symbolsRefs))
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
// archivo enlazan a la línea de la misma página y van primero.
func (e symEnv) rows(defs []symbols.Def, here string) []SymRow {
	out := make([]SymRow, 0, len(defs))
	for _, d := range defs {
		href := e.links.PermaFile(d.Path) + "#L" + strconv.Itoa(d.Line)
		if here != "" && d.Path == here {
			href = "#L" + strconv.Itoa(d.Line)
		}
		out = append(out, SymRow{Name: d.Name, Kind: d.Kind, KindLabel: symKindLabel(d.Kind), Lang: d.Lang, LangLabel: symbols.LangLabel(d.Lang),
			Path: d.Path, Line: d.Line, Scope: d.Scope, Sig: d.Sig, Href: href})
	}
	if here != "" {
		sort.SliceStable(out, func(i, j int) bool { return (out[i].Path == here) && (out[j].Path != here) })
	}
	return out
}

// validName acepta un identificador de programa (lo que puede llevar `data-sim` o ir en `nombre=`).
func validName(s string) bool {
	if s == "" || len(s) > 120 || !utf8.ValidString(s) {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || r == '$' || r == '~' || unicode.IsLetter(r):
		case i > 0 && (unicode.IsDigit(r) || r == '?' || r == '!'):
		default:
			return false
		}
	}
	return true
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
}

func (s *Server) symbolsDefs(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	e, ok := s.symFor(w, r, ref)
	if !ok {
		return
	}
	name := r.URL.Query().Get("nombre")
	if !validName(name) {
		s.fail(w, r, http.StatusBadRequest, "Ese nombre no es un identificador", "Los símbolos son nombres de programa: letras, dígitos y guion bajo.")
		return
	}
	here, _ := cleanPath(r.URL.Query().Get("desde"))
	ctx := r.Context()
	left, pathsOK := s.symEnsure(ctx, ref.Project, e.tx, symEnsureFiles)
	defs, err := s.symService().Defs(ctx, ref.Project, e.tx, name, symMaxDefs+1)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el índice de símbolos", err.Error())
		return
	}
	vm := SymDefsVM{Name: name, Left: left, Paths: !pathsOK, At: e.tx, Base: ref.Base(), AtTip: e.atTip}
	if len(defs) > symMaxDefs {
		vm.More, defs = true, defs[:symMaxDefs]
	}
	vm.Rows = e.rows(defs, here)
	q := url.Values{"nombre": {name}, "en": {at(e.tx)}}
	if here != "" {
		q.Set("desde", here)
	}
	vm.RefsURL = ref.Base() + "/simbolos/referencias?" + q.Encode()
	vm.SymURL = ref.Base() + "/simbolos?q=" + url.QueryEscape(name) + "&en=" + at(e.tx)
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
	e, ok := s.symFor(w, r, ref)
	if !ok {
		return
	}
	name := r.URL.Query().Get("nombre")
	if !validName(name) {
		s.fail(w, r, http.StatusBadRequest, "Ese nombre no es un identificador", "Los símbolos son nombres de programa: letras, dígitos y guion bajo.")
		return
	}
	here, _ := cleanPath(r.URL.Query().Get("desde"))
	vm := s.symRefs(r.Context(), e, name, here)
	s.render(w, r, http.StatusOK, symRefsFragment(vm))
}

// symRefs busca las apariciones de la palabra completa en el árbol de @N: primero los archivos que la contienen (índice invertido),
// luego sus líneas leyendo cada archivo una sola vez (se guarda por versión, que es inmutable).
func (s *Server) symRefs(ctx context.Context, e symEnv, name, here string) SymRefsVM {
	p := e.ref.Project
	vm := SymRefsVM{Name: name, At: e.tx, TextURL: e.ref.Base() + "/buscar?modo=texto&pal=1&q=" + url.QueryEscape(name) + "&en=" + at(e.tx)}
	svc := s.symService()
	_, pathsOK := s.symEnsure(ctx, p, e.tx, symEnsureFiles)
	vm.Paths = !pathsOK
	files, err := svc.RefFiles(ctx, p, e.tx, name, symMaxRefFiles+1)
	if err != nil {
		vm.Err = "No pudimos leer el índice de referencias."
		return vm
	}
	if len(files) > symMaxRefFiles {
		vm.MoreFiles, files = true, files[:symMaxRefFiles]
	}
	if here != "" {
		sort.SliceStable(files, func(i, j int) bool { return files[i].Path == here && files[j].Path != here })
	}
	defs, _ := svc.Defs(ctx, p, e.tx, name, 300)
	isDef := map[string]bool{}
	for _, d := range defs {
		isDef[d.Path+":"+strconv.Itoa(d.Line)] = true
	}
	type found struct {
		occ []symbols.Occurrence
		err error
	}
	res := make([]found, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, f := range files {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			defer obs.Rescue("web.simbolos", &res[i].err)
			occ, err := memo(s.cache, fmt.Sprintf("symocc:%s:%d:%s:%s", jigKey(p), f.Tx, f.Path, name), forever, func() ([]symbols.Occurrence, error) {
				return svc.Occurrences(ctx, p, f, name)
			})
			res[i] = found{occ, err}
		}()
	}
	wg.Wait()
	failed := false
	for i, f := range files {
		if res[i].err != nil { // no se da la lista por completa
			failed, vm.MoreFiles = true, true
			continue
		}
		if len(res[i].occ) == 0 {
			continue
		}
		fv := SymRefFileVM{Path: f.Path, Href: e.links.PermaFile(f.Path), Count: len(res[i].occ)}
		for _, o := range res[i].occ {
			if vm.Total >= symMaxRefTotal {
				vm.Capped = true
				fv.More++
				continue
			}
			if len(fv.Occ) >= symMaxPerFile {
				fv.More++
				continue
			}
			href := fv.Href + "#L" + strconv.Itoa(o.Line)
			if here != "" && f.Path == here {
				href = "#L" + strconv.Itoa(o.Line)
			}
			fv.Occ = append(fv.Occ, SymOccVM{Line: o.Line, Text: o.Text, Href: href, IsDef: isDef[f.Path+":"+strconv.Itoa(o.Line)]})
			vm.Total++
		}
		if len(fv.Occ) > 0 {
			vm.Files = append(vm.Files, fv)
		}
	}
	if failed && len(vm.Files) == 0 {
		vm.Err = "No pudimos leer los archivos donde aparece. Vuelve a cargar en unos segundos."
	}
	return vm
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
}

// SymOutlineVM es el contenido del panel «Símbolos» de un archivo.
type SymOutlineVM struct {
	Path  string
	Rows  []SymOutlineRow
	Lang  string
	Skip  string // motivo por el que el archivo no se indexa
	Known bool   // el lenguaje se entiende
	Err   string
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
	for _, sy := range fs.Symbols {
		vm.Rows = append(vm.Rows, SymOutlineRow{Name: sy.Name, Kind: sy.Kind, KindLabel: symKindLabel(sy.Kind), Line: sy.Line, Scope: sy.Scope, Sig: sy.Sig})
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
	Otro     string // el tronco que se pidió; los símbolos solo cubren principal
	Totals   symbols.Totals
	Left     int
	Paths    bool
	Kinds    []SymOpt
	Langs    []SymOpt
	Filtered bool
}

func (s *Server) symbolsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	otro := s.otroTronco(r, ref.Project, r.URL.Query().Get("en"))
	if otro != "" { // el @N era de otro tronco: se mira la punta de principal y la página lo dice
		q := r.URL.Query()
		q.Del("en")
		r = r.Clone(ctx)
		r.URL.RawQuery = q.Encode()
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
	vm := SymbolsVM{Page: pg, Otro: otro, Base: ref.Base(), Q: text, Contains: q.Get("coincide") != "empieza", Tx: e.tx, Tip: e.tip, AtTip: e.atTip}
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
	// Contar todas las definiciones cuesta ~100 ms en un proyecto grande: con el índice completo, un @N ya no cambia.
	totals := func() (symbols.Totals, error) { return svc.TotalsAt(ctx, ref.Project, e.tx) }
	if left == 0 && pathsOK {
		vm.Totals, _ = memo(s.cache, fmt.Sprintf("symtot:%s:%d", jigKey(ref.Project), e.tx), forever, totals)
	} else {
		vm.Totals, _ = totals()
	}
	if text != "" {
		defs, err := svc.Search(ctx, ref.Project, e.tx, symbols.Query{Text: text, Contains: vm.Contains, Kinds: kinds, Langs: langs, Limit: symSearchLimit + 1})
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar símbolos", err.Error())
			return
		}
		if len(defs) > symSearchLimit {
			vm.More, defs = true, defs[:symSearchLimit]
		}
		vm.Rows = e.rows(defs, "")
		for _, d := range defs {
			if strings.EqualFold(d.Name, text) && (vm.Exact == "" || d.Name == text) {
				vm.Exact = d.Name
			}
		}
		if vm.Exact != "" {
			refs := s.symRefs(ctx, e, vm.Exact, "")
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

// linkSymbols marca en el código resaltado los nombres que tienen definición en el proyecto, para poder hacer clic en ellos.
// Si la versión del archivo aún no está en el índice, la indexa con el texto que ya se tiene.
func (s *Server) linkSymbols(ctx context.Context, p store.Project, vm *FileVM, data []byte, lines []string) []string {
	lang := symbols.LangOf(vm.Path)
	if lang == "" {
		return lines
	}
	svc := s.symService()
	if vm.Version > 0 && vm.Kind == KindText {
		if f, err := svc.InFile(ctx, p, vm.Path, vm.Version); err == nil && !f.Indexed {
			_ = svc.IndexContent(ctx, p, vm.Path, vm.Version, data)
		}
	}
	names := highlight.NameTokens(lines)
	if len(names) == 0 {
		return lines
	}
	if s.jobs == nil { // sin cola de trabajos (pruebas, instalaciones mínimas) se indexa lo que falte en la propia petición, con tope
		s.symEnsure(ctx, p, vm.Ref.Tx, symEnsureFiles)
	}
	known, err := svc.Known(ctx, p, vm.Ref.Tx, names)
	if err != nil || len(known) == 0 {
		s.kickSymbols(ctx, p, vm.Ref.Tx)
		return lines
	}
	base := vm.L.Base
	en := ""
	if !vm.Ref.AtTip {
		en = "&en=" + at(vm.Ref.Tx)
	}
	out, _ := highlight.LinkNames(lines, known, func(name string) string {
		return base + "/simbolos?q=" + url.QueryEscape(name) + en
	})
	s.kickSymbols(ctx, p, vm.Ref.Tx)
	return out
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
