package usos

// Lo que un archivo trae de fuera: qué nombres suyos pueden estar definidos en otro proyecto (para hacerlos pulsables y ofrecer
// «ir a la definición») y con qué nombre se llaman allí. Solo lee el texto del propio archivo.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/symbols"
)

// maxExternal acota los nombres que se devuelven de un archivo.
const maxExternal = 2000

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// Las bibliotecas propias de cada lenguaje: no son proyectos de nadie, así que sus nombres no se enlazan.
var (
	goStd = words(`archive arena bufio builtin bytes cmp compress container context crypto database debug embed encoding errors
		expvar flag fmt go hash html image index io iter log maps math mime net os path plugin reflect regexp runtime slices sort
		strconv strings structs sync syscall testing text time unicode unique unsafe weak`)
	jsBuiltin = words(`assert buffer child_process cluster console crypto dgram dns events fs http http2 https net os path process
		querystring readline stream string_decoder timers tls tty url util v8 vm worker_threads zlib`)
	pyStd = words(`__future__ abc argparse array ast asyncio base64 bisect builtins calendar codecs collections concurrent
		configparser contextlib copy csv ctypes dataclasses datetime decimal difflib dis email enum errno fnmatch fractions
		functools gc getpass gettext glob gzip hashlib heapq hmac html http importlib inspect io ipaddress itertools json
		logging lzma math mimetypes multiprocessing numbers operator os pathlib pickle pkgutil platform plistlib pprint
		queue random re reprlib secrets select selectors shlex shutil signal site socket sqlite3 ssl stat statistics string
		struct subprocess sys sysconfig tarfile tempfile textwrap threading time timeit tkinter token tokenize tomllib
		traceback types typing unicodedata unittest urllib uuid venv warnings weakref xml zipfile zipimport zlib zoneinfo`)
	rustStd = words(`std core alloc crate self super Self proc_macro test`)
)

var goMajorRE = regexp.MustCompile(`^v[0-9]+$`)

// goLocal es el nombre con el que se suele usar un paquete que se importa sin alias.
func goLocal(spec string) string {
	base := path.Base(spec)
	if goMajorRE.MatchString(base) && path.Dir(spec) != "." {
		base = path.Base(path.Dir(spec))
	}
	if i := strings.LastIndex(base, ".v"); i > 0 {
		base = base[:i]
	}
	base = strings.TrimSuffix(strings.TrimPrefix(base, "go-"), "-go")
	return base
}

// memberNames llama a add con lo que se escribe detrás de `prefix` seguido de sep.
func memberNames(masked, prefix, sep string, add func(string)) {
	eachWord(masked, prefix, func(at int) {
		if before(masked, at) == '.' {
			return
		}
		rest := strings.TrimLeft(masked[at+len(prefix):], " \t\n")
		if sep == "." {
			rest = strings.TrimPrefix(rest, "?")
		}
		rest, ok := strings.CutPrefix(rest, sep)
		if !ok {
			return
		}
		rest = strings.TrimLeft(rest, " \t\n")
		n := 0
		for n < len(rest) && isIdent(rest[n]) {
			n++
		}
		add(rest[:n])
	})
}

// jsOutside dice si una especificación de importación es de un paquete (no una ruta del propio proyecto ni de Node).
func jsOutside(spec string) bool {
	for _, p := range []string{".", "/", "#", "~", "@/", "node:"} {
		if strings.HasPrefix(spec, p) {
			return false
		}
	}
	first, _, _ := strings.Cut(spec, "/")
	return spec != "" && !jsBuiltin[first]
}

// jsStmt es una sentencia import, export…from o require y los bytes que ocupa.
type jsStmt struct {
	clause, spec string
	from, to     int
	require      bool
}

func jsStatements(src, masked string) []jsStmt {
	var out []jsStmt
	for i, re := range []*regexp.Regexp{jsImportRE, jsExportRE, jsRequireRE} {
		for _, m := range re.FindAllStringSubmatchIndex(src, 500) {
			if masked[m[0]] != src[m[0]] { // dentro de un comentario o de una cadena
				continue
			}
			out = append(out, jsStmt{clause: src[m[2]:m[3]], spec: src[m[4]:m[5]], from: m[0], to: m[1], require: i == 2})
		}
	}
	return out
}

// External son los nombres de un archivo que vienen de una importación de fuera: lo que se importa suelto y lo que se escribe
// detrás de un paquete o módulo importado. Sirve para saber qué se puede buscar en otros proyectos; no dice que esté en alguno.
func External(file, raw string) (out []string) {
	defer ajeno.Red("usos.externos", func(error) { out = nil })
	return externalHere(file, raw)
}

func externalHere(file, raw string) []string {
	family := familyOf(file)
	if family == "" || len(raw) > symbols.MaxBytes {
		return nil
	}
	set := map[string]bool{}
	add := func(n string) {
		if len(set) < maxExternal && symbols.ValidName(n) {
			set[n] = true
		}
	}
	if family == famGo {
		if isTempl(file) {
			templExternal(raw, add)
		} else {
			goExternal(raw, add)
		}
		return slices.Sorted(maps.Keys(set))
	}
	src := symbols.Normalize([]byte(raw))
	masked := symbols.Mask(symbols.LangOf(file), src)
	seen := map[string]bool{} // un mismo módulo importado muchas veces se recorre una
	members := func(prefix, sep string) {
		if len(seen) < 100 && !seen[prefix] && prefix != "" {
			seen[prefix] = true
			memberNames(masked, prefix, sep, add)
		}
	}
	if x := families[family]; x != nil {
		x.external(src, masked, add, members)
		return slices.Sorted(maps.Keys(set))
	}
	switch family {
	case famJS:
		for _, s := range jsStatements(src, masked) {
			if !jsOutside(s.spec) {
				continue
			}
			def, star, named := jsClause(s.clause)
			if s.require && def != "" {
				star, def = def, ""
			}
			for _, local := range named {
				add(local)
			}
			add(def)
			members(def, ".")
			members(star, ".")
		}
	case famPython:
		outside := func(spec string) bool {
			top, _, _ := strings.Cut(spec, ".")
			return top != "" && !pyStd[top]
		}
		for _, m := range pyFromRE.FindAllStringSubmatch(masked, 500) {
			if !outside(m[1]) {
				continue
			}
			for _, it := range pyItems(m[2]) {
				local := it[1]
				if local == "" {
					local = it[0]
				}
				add(local)
				members(local, ".") // puede ser un submódulo
			}
		}
		for _, m := range pyPlainRE.FindAllStringSubmatch(masked, 500) {
			for _, it := range pyItems(m[1]) {
				if !outside(it[0]) {
					continue
				}
				local := it[1]
				if local == "" {
					local = it[0]
				}
				members(local, ".")
			}
		}
	case famRust:
		for _, u := range rustUseTrees(masked) {
			if rustStd[u.segs[0]] {
				continue
			}
			local := u.alias
			if local == "" {
				local = u.segs[len(u.segs)-1]
			}
			if local != "*" {
				add(local)
				members(local, "::")
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}

func goExternal(raw string, add func(string)) {
	f, _ := parser.ParseFile(token.NewFileSet(), "x.go", raw, 0)
	if f == nil {
		return
	}
	packages := map[string]bool{} // cómo se llaman los de fuera
	other := map[string]bool{}    // y los demás importados
	var guessed []string          // los de fuera sin alias: su nombre se adivina por la ruta
	for _, im := range f.Imports {
		spec, _ := strconv.Unquote(im.Path.Value)
		local := goLocal(spec)
		if im.Name != nil {
			local = im.Name.Name
		}
		if local == "_" || local == "." {
			continue
		}
		if first, _, _ := strings.Cut(spec, "/"); spec == "" || goStd[first] {
			// La estándar se usa por el último tramo (go/ast es «ast»).
			if im.Name == nil {
				local = path.Base(spec)
			}
			other[local] = true
			continue
		}
		packages[local] = true
		if im.Name == nil {
			guessed = append(guessed, local)
		}
	}
	if len(packages) == 0 {
		return
	}
	// `x.Nombre` con x sin declarar en el archivo: un paquete, o algo de otro archivo del mismo paquete.
	used := map[string][]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if x, plain := sel.X.(*ast.Ident); plain && x.Obj == nil && token.IsExported(sel.Sel.Name) && len(used) < maxExternal {
				used[x.Name] = append(used[x.Name], sel.Sel.Name)
			}
		}
		return true
	})
	// Si un paquete de fuera no se usa por el nombre adivinado, se llama de otra forma: vale cualquier x que no sea otro importado.
	renamed := slices.ContainsFunc(guessed, func(local string) bool { return used[local] == nil })
	for x, names := range used {
		if packages[x] || renamed && !other[x] {
			for _, n := range names {
				add(n)
			}
		}
	}
}

// mayImport dice si el archivo puede traer algo de fuera; sin eso no se mira ningún otro proyecto.
func mayImport(family, raw string) bool {
	switch family {
	case famJS:
		return strings.Contains(raw, "import") || strings.Contains(raw, "require") || strings.Contains(raw, "export")
	case famRust:
		return strings.Contains(raw, "::")
	}
	if x := families[family]; x != nil {
		return slices.ContainsFunc(x.mayImport, func(w string) bool { return strings.Contains(raw, w) })
	}
	return strings.Contains(raw, "import")
}

// brought dice con qué nombres puede llamarse en su origen lo que raw llama name (una importación con alias lo cambia) y en qué
// líneas de sus sentencias de importación aparece.
func brought(family, raw, name string) (names []string, lines []int) {
	names = []string{name}
	if family == famGo {
		return names, nil
	}
	src := symbols.Normalize([]byte(raw))
	lang := map[string]string{famJS: symbols.TypeScript, famPython: symbols.Python, famRust: symbols.Rust}[family]
	masked := symbols.Mask(lang, src)
	at := lineCounter(src)
	mark := func(orig string, from, to int) {
		if orig != "default" && orig != "*" && len(names) < 8 {
			names = appendNew(names, orig)
		}
		for n, last := at(from), at(to); n <= last && len(lines) < 500; n++ {
			lines = append(lines, n)
		}
	}
	if x := families[family]; x != nil {
		masked = symbols.Mask(x.langs[0], src)
		x.brought(masked, name, mark)
		return names, lines
	}
	switch family {
	case famJS:
		for _, s := range jsStatements(src, masked) {
			def, star, named := jsClause(s.clause)
			for orig, local := range named {
				if local == name || orig == name {
					mark(orig, s.from, s.to)
				}
			}
			if def == name || star == name {
				mark(name, s.from, s.to)
			}
		}
	case famPython:
		for _, m := range pyFromRE.FindAllStringSubmatchIndex(masked, 500) {
			for _, it := range pyItems(masked[m[4]:m[5]]) {
				if it[0] == name || it[1] == name {
					mark(it[0], m[0], m[1])
				}
			}
		}
	case famRust:
		for _, u := range rustUseTrees(masked) {
			last := u.segs[len(u.segs)-1]
			if last == name || u.alias == name {
				end := strings.IndexByte(masked[u.at:], ';')
				mark(last, u.at, u.at+max(end, 0))
			}
		}
	}
	return names, lines
}
