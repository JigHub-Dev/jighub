package usos

// C y C++. Lo que se usa desde fuera es lo que declara una cabecera: quien lo usa la incluye y lo nombra. No hay un gestor de
// dependencias único, así que solo es seguro con la cabecera incluida por una ruta con carpeta (`<proyecto/x.h>`) y la
// dependencia declarada en vcpkg.json, conanfile o CMakeLists.txt; lo demás es «posible», también lo que llega por una
// cabecera intermedia (incluye.go).

import (
	"context"
	"encoding/json"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

const famC = "c"

var cFamily = family{
	langs:     []string{symbols.C, symbols.Cpp},
	manifests: []string{"vcpkg.json", "conanfile.txt", "conanfile.py", "cmakelists.txt"},
	mayImport: []string{"include"},
	origin:    cOrigin,
	analyzer:  cAnalyzer,
	external:  cExternal,
	brought:   func(string, string, func(string, int, int)) {},
	public:    func(_, _, _ string) bool { return true },
}

var (
	cIncludeRE = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*include[ \t]*[<"]([\w./+-]+)[>"]`)
	cProjectRE = regexp.MustCompile(`(?im)^[ \t]*project[ \t]*\([ \t]*"?([A-Za-z_][\w.+-]*)`)
	conanName  = regexp.MustCompile(`(?m)^[ \t]*name[ \t]*=[ \t]*["']([\w.+-]+)["']`)
	conanRef   = regexp.MustCompile(`(?m)(?:^|["'])([A-Za-z0-9_][\w.+-]*)/(?:\[[^\]\n]*\]|\d[\w.+-]*)`)
	cmakeUseRE = regexp.MustCompile(`(?i)\b(?:find_package|FetchContent_Declare|CPMAddPackage)[ \t\n]*\([ \t\n]*(?:NAME[ \t]+)?"?([A-Za-z_][\w.+-]*)`)
	cCallRE    = regexp.MustCompile(`\b([A-Za-z_]\w*)[ \t]*\(`)
	cScopedRE  = regexp.MustCompile(`\b([A-Za-z_]\w*)::([A-Za-z_]\w*)`)
	cUsingNS   = regexp.MustCompile(`(?m)\busing[ \t]+namespace[ \t]+([\w:]+)[ \t]*;`)
	// Cabeceras de C, C++ y del sistema: no son de ningún proyecto.
	cSystem = words(`assert.h ctype.h errno.h float.h inttypes.h limits.h locale.h math.h setjmp.h signal.h stdarg.h stdbool.h
		stddef.h stdint.h stdio.h stdlib.h string.h time.h wchar.h unistd.h fcntl.h pthread.h dirent.h dlfcn.h netdb.h poll.h
		semaphore.h windows.h algorithm array atomic cassert cctype cerrno chrono cmath condition_variable cstddef cstdint
		cstdio cstdlib cstring ctime deque exception filesystem fstream functional future initializer_list iomanip iostream
		iterator limits list map memory mutex numeric optional ostream queue random regex set sstream stack stdexcept string
		string_view thread tuple type_traits unordered_map unordered_set utility variant vector`)
	cKeywords = words(`if for while switch return sizeof catch defined static_assert alignof decltype typeof new delete throw assert
		printf fprintf sprintf snprintf malloc calloc realloc free memcpy memset memmove strlen strcmp strncmp exit abort`)
)

func cHeader(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".h", ".hpp", ".hh", ".hxx":
		return true
	}
	return false
}

// cSystemHeader dice si una cabecera es del lenguaje o del sistema.
func cSystemHeader(spec string) bool {
	first, _, _ := strings.Cut(spec, "/")
	return cSystem[spec] || first == "sys" || first == "arpa" || first == "netinet" || first == "linux"
}

// includePath es como se suele incluir una cabecera: lo que cuelga de la última carpeta `include` o `src`.
func includePath(file string) string {
	parts := strings.Split(file, "/")
	for _, root := range []string{"include", "src"} {
		for i := len(parts) - 2; i >= 0; i-- {
			if parts[i] == root {
				return strings.Join(parts[i+1:], "/")
			}
		}
	}
	return file
}

// cProject es el nombre con el que un manifiesto publica su biblioteca ("" si no lo dice).
func cProject(m manifest) string {
	switch strings.ToLower(path.Base(m.Path)) {
	case "vcpkg.json":
		var v struct {
			Name string `json:"name"`
		}
		if json.Unmarshal([]byte(m.Src), &v) == nil {
			return strings.ToLower(v.Name)
		}
	case "conanfile.py":
		if n := conanName.FindStringSubmatch(m.Src); n != nil {
			return strings.ToLower(n[1])
		}
	case "cmakelists.txt":
		if n := cProjectRE.FindStringSubmatch(m.Src); n != nil {
			return strings.ToLower(n[1])
		}
	}
	return ""
}

// cRequires son los nombres (en minúsculas) de las bibliotecas que pide un manifiesto.
func cRequires(m manifest) []string {
	var out []string
	add := func(n string) {
		if n != "" && len(out) < 500 {
			out = append(out, strings.ToLower(n))
		}
	}
	switch strings.ToLower(path.Base(m.Path)) {
	case "vcpkg.json":
		var v struct {
			Deps []json.RawMessage `json:"dependencies"`
		}
		if json.Unmarshal([]byte(m.Src), &v) != nil {
			return nil
		}
		for _, raw := range v.Deps {
			var name string
			if json.Unmarshal(raw, &name) != nil {
				var obj struct {
					Name string `json:"name"`
				}
				if json.Unmarshal(raw, &obj) != nil {
					continue
				}
				name = obj.Name
			}
			add(name)
		}
	case "conanfile.txt", "conanfile.py":
		for _, r := range conanRef.FindAllStringSubmatch(m.Src, 500) {
			add(r[1])
		}
	case "cmakelists.txt":
		for _, r := range cmakeUseRE.FindAllStringSubmatch(m.Src, 500) {
			add(r[1])
		}
	}
	return out
}

func cOrigin(o *Origin, manifests []manifest, _ string) string {
	if slices.Contains(sigWords(o.sig), "static") && o.scope == "" {
		return "Es `static`: solo se ve en su archivo."
	}
	header := o.Path
	if !cHeader(o.Path) {
		header = strings.TrimSuffix(o.Path, path.Ext(o.Path)) + ".h"
		o.Doubt = append(o.Doubt, "la definición no está en una cabecera: se supone la de su mismo nombre")
	}
	spec := includePath(header)
	o.header, o.Exact = header, []string{spec}
	if header != spec && !slices.Contains(o.Exact, header) {
		o.Exact = append(o.Exact, header)
	}
	if base := path.Base(spec); base != spec {
		o.Exact = append(o.Exact, base)
	}
	o.Package = spec
	o.word = o.Name
	o.Member = o.scope != "" && !cNamespaceOnly(o)
	named := slices.DeleteFunc(slices.Clone(manifests), func(m manifest) bool { return cProject(m) == "" || !ancestor(m.Path, o.Path) })
	if m, ok := nearest(o.Path, named, func(m manifest) string { return m.Path }); ok {
		o.Dist = cProject(m)
	}
	return ""
}

// cNamespaceOnly supone que un ámbito en minúsculas es un espacio de nombres y no una clase.
func cNamespaceOnly(o *Origin) bool {
	last := o.scope[strings.LastIndexByte(o.scope, '.')+1:]
	return o.Kind != symbols.KindMethod && last != "" && last == strings.ToLower(last)
}

func cAnalyzer(ctx context.Context, s Search, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error) {
	if o.Dist != "" && slices.ContainsFunc(manifests, func(m manifest) bool { return cProject(m) == o.Dist }) {
		return nil, nil
	}
	// Con una cabecera suya en la misma ruta (o una copia del proveedor), incluye la suya.
	spec := o.Exact[0]
	own, err := s.versions(ctx, `SELECT path, tx FROM path_current
		WHERE project_id = $1 AND live AND name_lower = $2 AND strpos('/' || path, $3) > 0 LIMIT 1`,
		p.ID, strings.ToLower(path.Base(spec)), "/"+spec)
	if err != nil || len(own) > 0 {
		return nil, err
	}
	requires := map[string][]string{}
	for _, m := range manifests {
		requires[m.Path] = cRequires(m)
	}
	open := func(in store.Project, from, inc string) header { return s.header(ctx, in, from, inc) }
	via := func(file, inc string, declared bool) bool { return includeReaches(o, p, file, inc, declared, open) }
	return func(file, src string) (File, bool) { return cUsesVia(o, requires, file, src, via) }, nil
}

// cUses mira un archivo sin seguir las cabeceras que incluye; requires es lo que pide cada manifiesto del proyecto, por su ruta.
func cUses(o *Origin, requires map[string][]string, file, raw string) (File, bool) {
	return cUsesVia(o, requires, file, raw, nil)
}

// cUsesVia es cUses; via dice si una inclusión que no es la de o acaba trayéndola (nil: no se mira).
func cUsesVia(o *Origin, requires map[string][]string, file, raw string, via func(file, spec string, declared bool) bool) (File, bool) {
	if !strings.Contains(raw, o.Name) {
		return File{}, false
	}
	src, masked := maskedSource(file, raw)
	res := newFound(src)
	var spans [][2]int
	spec := ""
	type other struct {
		spec string
		line int
	}
	var others []other // las demás inclusiones, por si alguna la trae
	at := lineCounter(src)
	quoted(src, masked, cIncludeRE, func(inc string, from, to int) {
		spans = append(spans, [2]int{from, to})
		switch {
		case slices.Contains(o.Exact, inc):
			if spec == "" || len(inc) > len(spec) {
				spec = inc
				res.imported(at(from))
			}
		case len(others) < maxIncludeRoots && !cSystemHeader(inc):
			others = append(others, other{inc, at(from)})
		}
	})
	if spec == "" && (via == nil || len(others) == 0) {
		return File{}, false
	}
	declared := ""
	for _, m := range slices.Sorted(maps.Keys(requires)) {
		if o.Dist != "" && ancestor(m, file) && slices.Contains(requires[m], o.Dist) {
			declared = m
			break
		}
	}
	holder := strings.ReplaceAll(o.scope, ".", "::")
	var lines []int
	switch {
	case holder == "":
		lines = cLoose(masked, o.Name, spans)
	default:
		lines = qualifiedBy(masked, holder, "::", o.Name, spans)
		opened := slices.ContainsFunc(cUsingNS.FindAllStringSubmatch(masked, 100), func(m []string) bool { return m[1] == holder })
		if opened {
			lines = append(lines, cLoose(masked, o.Name, spans)...)
		}
	}
	through := ""
	if spec == "" && (len(lines) > 0 || o.Member) {
		for _, inc := range others {
			if via(file, inc.spec, declared != "") {
				through = inc.spec
				res.imported(inc.line)
				break
			}
		}
	}
	if spec == "" && through == "" {
		return File{}, false
	}
	switch {
	case len(lines) == 0:
	case through != "":
		res.doubt("la cabecera llega a través de «" + through + "», y al compilar esa inclusión puede quedar fuera")
		res.maybe = append(res.maybe, lines...)
	case strings.Contains(spec, "/"):
		res.sure = append(res.sure, lines...)
	default:
		res.doubt("incluye «" + spec + "» sin carpeta: puede ser de otra biblioteca")
		res.maybe = append(res.maybe, lines...)
	}
	if o.Member && len(lines) == 0 {
		if m := cMembers(masked, o.Name, spans); len(m) > 0 {
			res.doubt("es un miembro: sin analizar tipos no se sabe sobre qué valor se usa")
			res.maybe = append(res.maybe, m...)
		}
	}
	return res.file(o, declared)
}

// cLoose son las líneas donde name aparece suelto: no detrás de `.`, `->` o `::`.
func cLoose(masked, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		head := strings.TrimRight(masked[max(at-10, 0):at], " \t\n")
		if !inSpans(skip, at) && !strings.HasSuffix(head, ".") && !strings.HasSuffix(head, "->") && !strings.HasSuffix(head, "::") {
			out = append(out, line(at))
		}
	})
	return out
}

func cMembers(masked, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		head := strings.TrimRight(masked[max(at-10, 0):at], " \t\n")
		if !inSpans(skip, at) && (strings.HasSuffix(head, ".") || strings.HasSuffix(head, "->")) {
			out = append(out, line(at))
		}
	})
	return out
}

// cExternal: una cabecera ajena no dice qué trae, así que se ofrecen las llamadas y lo calificado.
func cExternal(src, masked string, add func(string), _ func(string, string)) {
	foreign := false
	quoted(src, masked, cIncludeRE, func(inc string, _, _ int) { foreign = foreign || !cSystemHeader(inc) })
	if !foreign {
		return
	}
	for _, m := range cCallRE.FindAllStringSubmatch(masked, maxHits) {
		if !cKeywords[m[1]] {
			add(m[1])
		}
	}
	for _, m := range cScopedRE.FindAllStringSubmatch(masked, maxHits) {
		if m[1] != "std" {
			add(m[2])
		}
	}
}
