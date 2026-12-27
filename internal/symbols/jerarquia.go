package symbols

// Jerarquía de llamadas de un proyecto: quién llama a una función y a qué llama, un nivel cada vez (docs/diseno/SIMBOLOS.md).
// Se compara el nombre y lo que se ve en el archivo (importaciones, tipo del valor, paquete de Go): no hay compilador. Lo que
// no se puede asegurar sale como «posible» con su porqué, y lo que seguro es otra cosa no sale.

import (
	"context"
	"path"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// CallFiles son los archivos que se leen buscando quién llama.
	CallFiles = 40
	// CallDefs son las definiciones de un nombre que se comparan.
	CallDefs = 30

	maxCallEntries = 60
	maxCallSites   = 5  // líneas por entrada; el recuento las cuenta todas
	maxCalleeNames = 60 // nombres distintos que se buscan de una función
	maxCallOthers  = 5
	maxOutside     = 40
	maxCallLookups = 24 // tipos de valor que se deducen releyendo el archivo
)

// CallSource es de dónde salen las definiciones y los archivos: el índice de principal o el de otro tronco.
type CallSource struct {
	Defs  func(ctx context.Context, name string, limit int) ([]Def, error)
	Files func(ctx context.Context, name string, limit int) ([]RefFile, error)
	Read  func(ctx context.Context, file string, tx uint64) ([]byte, error)
	// Complete: el índice cubre todo el árbol, así que «solo hay una definición» se puede afirmar.
	Complete bool
	// aliases es lo que un archivo trae por un alias de su tsconfig (alias.go); nil si no se mira.
	aliases func(ctx context.Context, file string, src []byte) ([]fromImport, error)
}

// CallSource es la de principal en @tx.
func (s *Service) CallSource(p store.Project, tx uint64, complete bool) CallSource {
	return CallSource{
		Complete: complete,
		aliases:  s.aliasSource(p, tx, ""),
		Defs: func(ctx context.Context, name string, limit int) ([]Def, error) {
			return s.Defs(ctx, p, tx, name, limit)
		},
		Files: func(ctx context.Context, name string, limit int) ([]RefFile, error) {
			return s.RefFiles(ctx, p, tx, name, limit)
		},
		Read: func(ctx context.Context, file string, at uint64) ([]byte, error) {
			data, _, err := s.JD.ReadFile(ctx, p.JigdProject, at, file, MaxBytes)
			return data, err
		},
	}
}

// TrunkCallSource es la de otro tronco.
func (s *Service) TrunkCallSource(p store.Project, ix *TrunkIndex) CallSource {
	return CallSource{
		Complete: !ix.Partial && ix.Cover.Missing == 0 && ix.Cover.Over == 0,
		aliases:  s.aliasSource(p, ix.Tx, ix.Trunk),
		Defs: func(_ context.Context, name string, limit int) ([]Def, error) {
			return ix.Defs(name, limit), nil
		},
		Files: func(_ context.Context, name string, limit int) ([]RefFile, error) {
			var out []RefFile
			for _, x := range ix.files {
				if _, found := slices.BinarySearch(x.f.words, name); found && len(out) < limit {
					out = append(out, RefFile{Path: x.path, Tx: x.tx, Lang: x.f.lang})
				}
			}
			return out, nil
		},
		Read: func(ctx context.Context, file string, at uint64) ([]byte, error) {
			data, _, err := s.JD.ReadFile(jigd.WithTrunk(ctx, ix.Trunk), p.JigdProject, at, file, MaxBytes)
			return data, err
		},
	}
}

// CallQuery es lo que se pregunta. Path y Line dicen cuál de las definiciones es; con una sola no hacen falta.
type CallQuery struct {
	Name    string
	Path    string
	Line    int
	Callees bool // a qué llama; sin él, quién la llama
}

// CallSite es una línea donde se llama.
type CallSite struct {
	Line int
	Col  int
	Text string
}

// CallEntry es, preguntando quién llama, la definición que contiene las llamadas (Def.Name vacío: código fuera de una
// función) y, preguntando a qué llama, la definición llamada. Las líneas de Sites son del archivo que llama.
type CallEntry struct {
	Def       Def
	Others    []Def  // a qué llama: las demás definiciones que podrían ser
	Certainty string // MatchSure o MatchPossible
	Why       string // por qué solo es posible
	Count     int
	Sites     []CallSite
}

// CallGraph es un nivel de la jerarquía.
type CallGraph struct {
	Target     *Def  // la función por la que se pregunta; nil si hay varias y no se dijo cuál, o ninguna
	Candidates []Def // las definiciones con ese nombre que se pueden llamar
	Entries    []CallEntry
	Outside    []string // a qué llama: nombres sin definición en el proyecto (biblioteca o valor de fuera)
	More       bool     // hay más de lo que se miró o se enseña
	Partial    bool     // algún archivo no se pudo leer
}

// callable dice si una definición se puede llamar. En Go y C un tipo delante de un paréntesis es una conversión.
func callable(d Def) bool {
	switch d.Kind {
	case KindFunc, KindMethod, KindMacro, KindTempl:
		return true
	case KindClass, KindStruct:
		f := family(d.Lang)
		return f != family(Go) && f != family(C) && d.Lang != Rust
	}
	return false
}

func callables(defs []Def) []Def {
	out := make([]Def, 0, len(defs))
	for _, d := range defs {
		if callable(d) {
			out = append(out, d)
		}
	}
	return out
}

func sameFamily(defs []Def, lang string) []Def {
	out := make([]Def, 0, len(defs))
	for _, d := range defs {
		if family(d.Lang) == family(lang) {
			out = append(out, d)
		}
	}
	return out
}

// pickTarget elige la definición preguntada: la de esa ruta y línea (o la que empieza justo antes), o la única que hay.
func pickTarget(defs []Def, file string, line int) *Def {
	if file == "" {
		if len(defs) == 1 {
			d := defs[0]
			return &d
		}
		return nil
	}
	var best *Def
	in := 0
	for i := range defs {
		if defs[i].Path != file {
			continue
		}
		in++
		if line < 1 || defs[i].Line <= line && (best == nil || defs[i].Line > best.Line) {
			best = &defs[i]
		}
	}
	if best == nil || line < 1 && in > 1 {
		return nil
	}
	d := *best
	return &d
}

// callFile es un archivo que llama, ya analizado.
type callFile struct {
	path    string
	src     []byte
	calls   fileCalls
	imports []fromImport
	read    bool // imports ya leído
	aliased func() []fromImport
}

type judger struct {
	complete bool
	lookups  int
	// unread: no se pudo leer lo que algún archivo trae por alias, así que puede faltar quien llama.
	unread bool
}

func (f *callFile) from() []fromImport {
	if !f.read {
		f.read, f.imports = true, fromImports(f.path, f.src)
		if f.aliased != nil {
			f.imports = append(f.imports, f.aliased()...)
		}
	}
	return f.imports
}

// enclosingScope es la clase o el receptor de la definición que contiene la llamada.
func (f *callFile) enclosingScope(c call) string {
	if c.in < 0 || f.calls.funcs[c.in].Scope == "" {
		return ""
	}
	return lastScope(f.calls.funcs[c.in].Scope)
}

func countDefs(all []Def, ok func(Def) bool) int {
	n := 0
	for _, d := range all {
		if ok(d) {
			n++
		}
	}
	return n
}

const (
	whyIncomplete = "puede haber otra definición con ese nombre sin indexar" // idioma: no: WhyIn lo traduce
	whyMany       = "hay varias definiciones con ese nombre"                 // idioma: no: WhyIn lo traduce
	whyNoType     = "no se sabe de qué tipo es el valor"                     // idioma: no: WhyIn lo traduce
	whyInherit    = "solo llega desde su clase o una que la herede"          // idioma: no: WhyIn lo traduce
)

// WhyIn dice en el idioma de ctx el porqué de una llamada (CallEntry.Why); otra cosa sale igual.
func WhyIn(ctx context.Context, why string) string {
	for _, t := range []idioma.Texto{textos.ProyectoBaseBSinIndexar, textos.ProyectoBaseBVariasDefs, textos.ProyectoBaseBTipoDesconocido,
		textos.ProyectoBaseBSoloClase, textos.ProyectoBaseBNoImporta, textos.ProyectoBaseBThisJS, textos.ProyectoBaseBSobreAlgo,
		textos.ProyectoBaseBTipoDeducido, textos.ProyectoBaseBImportConPunto, textos.ProyectoBaseBRaizDudosa, textos.ProyectoBaseBDiCual} {
		if why == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	if name, ok := strings.CutPrefix(why, "el valor parece de tipo "); ok { // idioma: no: prefijo que se compara
		return textos.ProyectoBaseBPareceTipo.T(ctx, name)
	}
	if rest, ok := strings.CutPrefix(why, "el valor es de tipo "); ok { // idioma: no: prefijo que se compara
		if name, ok := strings.CutSuffix(rest, " (puede ser una interfaz o embeberlo)"); ok { // idioma: no: sufijo que se compara
			return textos.ProyectoBaseBEsTipo.T(ctx, name)
		}
	}
	return why
}

// judge dice si la llamada c del archivo f puede ser a d, y con qué certeza ("" si no puede). all son las definiciones que se
// pueden llamar con ese nombre y del mismo lenguaje.
func (j *judger) judge(f *callFile, c call, d Def, all []Def) (certainty, why string) {
	lang := f.calls.lang
	if family(lang) != family(d.Lang) {
		return "", ""
	}
	one := func(ok func(Def) bool) (string, string) {
		switch {
		case countDefs(all, ok) > 1:
			return MatchPossible, whyMany
		case !j.complete:
			return MatchPossible, whyIncomplete
		}
		return MatchSure, ""
	}
	if family(lang) == family(Go) {
		return j.judgeGo(f, c, d, all, one)
	}
	method := d.Kind == KindMethod
	scope := ""
	if d.Scope != "" {
		scope = lastScope(d.Scope)
	}
	if c.sep == "" {
		if method {
			switch lang {
			case Java, CSharp, Kotlin, Swift, C, Cpp, Ruby:
			default: // en los demás un método no se llama sin decir sobre qué
				return "", ""
			}
			same := func(x Def) bool { return x.Kind == KindMethod }
			if d.Path == f.path && f.enclosingScope(c) == scope {
				return one(func(x Def) bool { return same(x) && x.Path == d.Path && x.Scope == d.Scope })
			}
			if d.Path != f.path && countDefs(all, func(x Def) bool { return x.Path == f.path }) > 0 {
				return "", ""
			}
			return MatchPossible, whyInherit
		}
		if d.Path == f.path {
			if countDefs(all, func(x Def) bool { return x.Path == f.path }) > 1 {
				return MatchPossible, whyMany
			}
			return MatchSure, ""
		}
		if countDefs(all, func(x Def) bool { return x.Path == f.path }) > 0 { // la del propio archivo tapa a las demás
			return "", ""
		}
		imports := f.from()
		if broughtBy(imports, d) == 0 {
			return one(func(x Def) bool { return broughtBy(imports, x) == 0 })
		}
		if countDefs(all, func(x Def) bool { return broughtBy(imports, x) == 0 }) > 0 {
			return "", ""
		}
		switch lang {
		case JavaScript, TypeScript, Python:
			return MatchPossible, "el archivo no importa ese nombre de ahí" // idioma: no: WhyIn lo traduce
		}
		return one(func(Def) bool { return true })
	}
	// sobre algo: `a.nombre()`
	if isSelf(lang, c.qual, c.sep) {
		if !method {
			return "", ""
		}
		if in := f.enclosingScope(c); in == scope && d.Path == f.path {
			if lang == JavaScript || lang == TypeScript {
				return MatchPossible, "en JavaScript `this` depende de cómo se llame" // idioma: no: WhyIn lo traduce
			}
			return MatchSure, ""
		} else if in != "" && countDefs(all, func(x Def) bool { return x.Path == f.path && lastScope(x.Scope) == in }) > 0 {
			return "", ""
		}
		return MatchPossible, whyInherit
	}
	if !method {
		// `modulo.nombre()`: el módulo importado se llama como su archivo
		file := path.Base(stem(d.Path))
		if file == "index" || file == "__init__" || file == "mod" {
			file = path.Base(path.Dir(d.Path))
		}
		if c.qual != "" && c.qual == file && (broughtBy(f.from(), d) < 2 || lang == Rust) {
			return one(func(x Def) bool { return stem(x.Path) == stem(d.Path) })
		}
		return MatchPossible, "se llama sobre algo: puede no ser esta función" // idioma: no: WhyIn lo traduce
	}
	if c.qual != "" && c.qual == scope { // `Tipo.metodo()`
		return one(func(x Def) bool { return lastScope(x.Scope) == scope })
	}
	if j.lookups < maxCallLookups && c.qual != "" {
		j.lookups++
		if r, ok := ReceiverAt(lang, f.src, c.line, c.name); ok {
			if r.Type == scope {
				certainty, why = one(func(x Def) bool { return lastScope(x.Scope) == scope })
				if certainty == MatchSure && !r.sure {
					return MatchPossible, "el tipo del valor se deduce, no está escrito" // idioma: no: WhyIn lo traduce
				}
				return certainty, why
			}
			if countDefs(all, func(x Def) bool { return lastScope(x.Scope) == r.Type }) > 0 {
				return "", ""
			}
			return MatchPossible, "el valor parece de tipo " + r.Type // idioma: no: WhyIn lo traduce
		}
	}
	return MatchPossible, whyNoType
}

// goDirImported dice si la ruta importada acaba en la carpeta dir del proyecto.
func goDirImported(spec, dir string) bool {
	return dir != "." && strings.HasSuffix(spec, "/"+dir)
}

func (j *judger) judgeGo(f *callFile, c call, d Def, all []Def, one func(func(Def) bool) (string, string)) (string, string) {
	dir, here := path.Dir(d.Path), path.Dir(f.path)
	method := d.Kind == KindMethod
	free := func(in string) func(Def) bool {
		return func(x Def) bool {
			return x.Kind != KindMethod && path.Dir(x.Path) == in && family(x.Lang) == family(Go)
		}
	}
	if c.sep == "" {
		if method {
			return "", ""
		}
		if dir != here {
			if goDirImported(f.calls.goImports["."], dir) {
				return MatchPossible, "llega por una importación con punto" // idioma: no: WhyIn lo traduce
			}
			return "", ""
		}
		return one(free(dir))
	}
	if c.pkg != "" { // `paquete.Nombre()`
		switch {
		case method:
			return "", ""
		case dir == ".":
			return MatchPossible, "no se sabe si esa ruta es la raíz de este proyecto" // idioma: no: WhyIn lo traduce
		case !goDirImported(c.pkg, dir):
			return "", ""
		}
		return one(free(dir))
	}
	if !method {
		return "", ""
	}
	scope := lastScope(d.Scope)
	if !c.typed {
		return MatchPossible, whyNoType
	}
	r := c.recv
	// El tipo es de otro paquete: su carpeta es en la que acaba la ruta importada.
	at := func(x Def) bool {
		in := path.Dir(x.Path)
		if r.Pkg == "" {
			return in == here
		}
		return goDirImported(r.Pkg, in)
	}
	mine := func(x Def) bool { return x.Kind == KindMethod && lastScope(x.Scope) == r.Type && at(x) }
	if r.Type == scope && at(d) {
		certainty, why := one(mine)
		if certainty == MatchSure && !r.sure {
			return MatchPossible, "el tipo del valor se deduce, no está escrito" // idioma: no: WhyIn lo traduce
		}
		return certainty, why
	}
	if countDefs(all, mine) > 0 { // otro tipo del proyecto tiene ese método
		return "", ""
	}
	if first, _, _ := strings.Cut(r.Pkg, "/"); r.Pkg != "" && !strings.Contains(r.Pkg, "/") && !strings.Contains(first, ".") {
		return "", "" // un tipo de la biblioteca del lenguaje
	}
	return MatchPossible, "el valor es de tipo " + r.Type + " (puede ser una interfaz o embeberlo)" // idioma: no: WhyIn lo traduce
}

// Calls devuelve un nivel de la jerarquía. Con error no se pudo leer el índice.
func Calls(ctx context.Context, src CallSource, q CallQuery) (CallGraph, error) {
	var out CallGraph
	defs, err := src.Defs(ctx, q.Name, CallDefs+1)
	if err != nil {
		return out, err
	}
	complete := src.Complete
	if len(defs) > CallDefs {
		defs, out.More, complete = defs[:CallDefs], true, false
	}
	out.Candidates = callables(defs)
	out.Target = pickTarget(out.Candidates, q.Path, q.Line)
	if len(out.Candidates) == 0 {
		return out, nil
	}
	j := &judger{complete: complete}
	if q.Callees {
		if out.Target != nil {
			err = j.callees(ctx, src, &out)
		}
		out.Partial = out.Partial || j.unread
		return out, err
	}
	err = j.callers(ctx, src, q, &out)
	out.Partial = out.Partial || j.unread
	return out, err
}

func (j *judger) load(ctx context.Context, src CallSource, file string, tx uint64, lang string, want func(string) bool) (*callFile, bool) {
	if ctx.Err() != nil {
		return nil, false
	}
	data, err := src.Read(ctx, file, tx)
	if err != nil {
		return nil, false
	}
	if Skip(file, data) != "" {
		return &callFile{path: file}, true
	}
	calls, ok := callsIn(ctx, lang, data, want)
	if !ok {
		return nil, false
	}
	f := &callFile{path: file, src: data, calls: calls}
	if src.aliases != nil {
		f.aliased = func() []fromImport {
			found, err := src.aliases(ctx, file, data)
			if err != nil {
				j.unread = true
			}
			return found
		}
	}
	return f, true
}

// addSite apunta una línea: las repetidas cuentan una vez en la lista.
func (e *CallEntry) addSite(c call) {
	e.Count++
	if n := len(e.Sites); n > 0 && e.Sites[n-1].Line == c.line || len(e.Sites) >= maxCallSites {
		return
	}
	e.Sites = append(e.Sites, CallSite{Line: c.line, Col: c.col, Text: c.text})
}

// mark deja la entrada con la mejor certeza de sus llamadas.
func (e *CallEntry) mark(certainty, why string) {
	switch {
	case certainty == MatchSure:
		e.Certainty, e.Why = MatchSure, ""
	case e.Certainty == "":
		e.Certainty, e.Why = certainty, why
	}
}

func (j *judger) callers(ctx context.Context, src CallSource, q CallQuery, out *CallGraph) error {
	targets := out.Candidates
	if out.Target != nil {
		targets = []Def{*out.Target}
	}
	files, err := src.Files(ctx, q.Name, CallFiles+1)
	if err != nil {
		return err
	}
	if len(files) > CallFiles {
		files, out.More = files[:CallFiles], true
	}
	// El archivo de la definición se mira siempre, y primero; después, los de su carpeta.
	near := targets[0].Path
	if !slices.ContainsFunc(files, func(f RefFile) bool { return f.Path == near }) {
		files = append(files, RefFile{Path: near, Tx: targets[0].Tx, Lang: targets[0].Lang})
	}
	closeness := func(f RefFile) int {
		switch {
		case f.Path == near:
			return 0
		case path.Dir(f.Path) == path.Dir(near):
			return 1
		}
		return 2
	}
	slices.SortStableFunc(files, func(a, b RefFile) int { return closeness(a) - closeness(b) })
	want := func(n string) bool { return n == q.Name }
	for _, file := range files {
		lang := LangOf(file.Path)
		if !slices.ContainsFunc(targets, func(d Def) bool { return family(d.Lang) == family(lang) }) {
			continue
		}
		f, ok := j.load(ctx, src, file.Path, file.Tx, lang, want)
		if !ok {
			out.Partial = true
			continue
		}
		if f.calls.cut {
			out.More = true
		}
		all := sameFamily(out.Candidates, lang)
		at := map[int]int{} // definición que contiene → entrada
		for _, c := range f.calls.calls {
			certainty, why := "", ""
			for _, d := range targets {
				if got, w := j.judge(f, c, d, all); got == MatchSure || got != "" && certainty == "" {
					certainty, why = got, w
				}
			}
			if certainty == "" {
				continue
			}
			if out.Target == nil && len(out.Candidates) > 1 {
				certainty, why = MatchPossible, "hay varias definiciones con ese nombre: di cuál (ruta y línea)" // idioma: no: WhyIn lo traduce
			}
			i, seen := at[c.in]
			if !seen {
				if len(out.Entries) >= maxCallEntries {
					out.More = true
					continue
				}
				def := Def{Path: file.Path, Tx: file.Tx, Lang: lang, Line: c.line}
				if c.in >= 0 {
					s := f.calls.funcs[c.in]
					def.Name, def.Kind, def.Line, def.Col, def.Scope, def.Sig = s.Name, s.Kind, s.Line, s.Col, s.Scope, s.Sig
				}
				i, at[c.in] = len(out.Entries), len(out.Entries)
				out.Entries = append(out.Entries, CallEntry{Def: def})
			}
			out.Entries[i].mark(certainty, why)
			out.Entries[i].addSite(c)
		}
	}
	// las seguras primero; dentro de cada grupo queda el orden de los archivos
	slices.SortStableFunc(out.Entries, func(a, b CallEntry) int { return matchRank(a.Certainty) - matchRank(b.Certainty) })
	return nil
}

// builtins son funciones del lenguaje: no se enseñan entre las de fuera.
var builtins = map[string]map[string]bool{
	Go: set("append", "cap", "clear", "close", "complex", "copy", "delete", "imag", "len", "make", "max", "min", "new", "panic",
		"print", "println", "real", "recover", "string", "int", "int64", "int32", "uint", "uint64", "byte", "rune", "float64", "bool", "error", "any"),
	Python: set("len", "print", "range", "str", "int", "float", "bool", "list", "dict", "set", "tuple", "isinstance", "enumerate", "zip"),
}

func (j *judger) callees(ctx context.Context, src CallSource, out *CallGraph) error {
	t := *out.Target
	lang := LangOf(t.Path)
	f, ok := j.load(ctx, src, t.Path, t.Tx, lang, func(string) bool { return true })
	if !ok {
		out.Partial = true
		return nil
	}
	// hasta dónde llega la función preguntada
	end := 0
	for _, s := range f.calls.funcs {
		if s.Line == t.Line && s.Name == t.Name {
			end = s.End
			break
		}
	}
	if end == 0 {
		end = Extent(lang, f.src, t.Line)
	}
	if f.calls.cut {
		out.More = true
	}
	known := map[string][]Def{}
	at := map[string]int{} // definiciones que podrían ser → entrada
	outside := map[string]bool{}
	for _, c := range f.calls.calls {
		if c.line < t.Line || c.line > end {
			continue
		}
		all, seen := known[c.name]
		if !seen {
			if len(known) >= maxCalleeNames {
				out.More = true
				continue
			}
			defs, err := src.Defs(ctx, c.name, CallDefs+1)
			if err != nil {
				if ctx.Err() != nil { // se acabó el plazo: lo ya visto se entrega, a medias
					out.Partial = true
					break
				}
				return err
			}
			if len(defs) > CallDefs {
				defs = defs[:CallDefs]
			}
			all = sameFamily(callables(defs), lang)
			known[c.name] = all
		}
		var found []Def
		sure, certainty, why := 0, "", ""
		for _, d := range all {
			got, w := j.judge(f, c, d, all)
			switch got {
			case "":
				continue
			case MatchSure:
				if sure == 0 {
					found = append([]Def{d}, found...)
				} else {
					found = append(found, d)
				}
				sure++
				certainty, why = MatchSure, ""
			default:
				found = append(found, d)
				if certainty == "" {
					certainty, why = got, w
				}
			}
		}
		if len(found) == 0 {
			label := c.name
			if c.qual != "" {
				label = c.qual + c.sep + c.name
			}
			if !c.bare && !(c.sep == "" && builtins[lang][c.name]) && !outside[label] {
				if len(out.Outside) < maxOutside {
					outside[label] = true
					out.Outside = append(out.Outside, label)
				} else {
					out.More = true
				}
			}
			continue
		}
		if sure == 1 {
			found = found[:1]
		} else if sure > 1 {
			certainty, why = MatchPossible, whyMany
		}
		var key strings.Builder
		for _, d := range found {
			key.WriteString(d.Path + ":" + strconv.Itoa(d.Line) + " ")
		}
		i, seen := at[key.String()]
		if !seen {
			if len(out.Entries) >= maxCallEntries {
				out.More = true
				continue
			}
			i, at[key.String()] = len(out.Entries), len(out.Entries)
			e := CallEntry{Def: found[0]}
			if len(found) > 1 {
				e.Others = found[1:min(len(found), 1+maxCallOthers)]
			}
			out.Entries = append(out.Entries, e)
		}
		out.Entries[i].mark(certainty, why)
		out.Entries[i].addSite(c)
	}
	return nil // en el orden en que se llaman
}
