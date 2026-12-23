package usos

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/symbols"
)

// jsPkg es lo que se lee de un package.json.
type jsPkg struct {
	Path    string
	Name    string
	Deps    map[string]string
	Entries []string // main, module, types y exports["."], relativos a su carpeta y sin extensión
}

func parsePackageJSON(at, src string) jsPkg {
	var d struct {
		Name     string            `json:"name"`
		Main     string            `json:"main"`
		Module   string            `json:"module"`
		Types    string            `json:"types"`
		Exports  json.RawMessage   `json:"exports"`
		Deps     map[string]string `json:"dependencies"`
		Dev      map[string]string `json:"devDependencies"`
		Peer     map[string]string `json:"peerDependencies"`
		Optional map[string]string `json:"optionalDependencies"`
	}
	p := jsPkg{Path: at, Deps: map[string]string{}}
	if json.Unmarshal([]byte(src), &d) != nil {
		return p
	}
	p.Name = d.Name
	for _, m := range []map[string]string{d.Deps, d.Dev, d.Peer, d.Optional} {
		for k, v := range m {
			p.Deps[k] = v
		}
	}
	entries := []string{d.Main, d.Module, d.Types}
	entries = append(entries, rootExports(d.Exports, 0)...)
	for _, e := range entries {
		if e != "" && len(p.Entries) < maxEntries {
			p.Entries = append(p.Entries, trimJSExt(path.Clean(e)))
		}
	}
	return p
}

// rootExports saca las rutas de exports que responden al nombre a secas.
func rootExports(raw json.RawMessage, depth int) []string {
	var s string
	if len(raw) == 0 || depth > 4 {
		return nil
	}
	if json.Unmarshal(raw, &s) == nil {
		return []string{s}
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	var out []string
	for k, v := range m {
		if !strings.HasPrefix(k, ".") || k == "." { // condiciones (import, require, types…) o la raíz
			out = append(out, rootExports(v, depth+1)...)
		}
	}
	return out
}

func trimJSExt(p string) string {
	for _, e := range []string{".d.ts", ".tsx", ".ts", ".jsx", ".js", ".mjs", ".cjs", ".mts", ".cts"} {
		if strings.HasSuffix(p, e) {
			return strings.TrimSuffix(p, e)
		}
	}
	return p
}

// jsOrigin completa o con el paquete npm de def. read lee un archivo del mismo proyecto ("" si no está).
func jsOrigin(o *Origin, pkgs []jsPkg, defSrc string, read func(string) string) string {
	named := slices.DeleteFunc(slices.Clone(pkgs), func(p jsPkg) bool { return p.Name == "" })
	pkg, found := nearest(o.Path, named, func(p jsPkg) string { return p.Path })
	if !found {
		return "No hay un package.json con nombre encima de su carpeta: otro proyecto no puede importarlo como paquete."
	}
	o.Package, o.Dist = pkg.Name, pkg.Name
	dir := path.Dir(pkg.Path)
	rel := trimJSExt(relDir(dir, o.Path))

	lang := symbols.LangOf(o.Path)
	text := symbols.Normalize([]byte(defSrc))
	masked := symbols.Mask(lang, text)
	lines := strings.Split(text, "\n")
	defLine := ""
	if o.Line >= 1 && o.Line <= len(lines) {
		defLine = strings.TrimSpace(lines[o.Line-1])
	}
	name := regexp.QuoteMeta(o.Name)
	switch {
	case o.Member:
	case strings.HasPrefix(defLine, "export default "):
		o.isDefault = true
	case strings.HasPrefix(defLine, "export "), strings.HasPrefix(defLine, "exports."), strings.HasPrefix(defLine, "module.exports"):
	case regexp.MustCompile(`\bexport\s+default\s+` + name + `\b`).MatchString(masked):
		o.isDefault = true
	case regexp.MustCompile(`(\bexport\s*\{|module\.exports\s*=\s*\{)[^}]*\b` + name + `\b`).MatchString(masked):
	case regexp.MustCompile(`\b(module\.)?exports\.` + name + `\b`).MatchString(masked):
	default:
		o.Doubt = append(o.Doubt, "en su archivo no se ve que se exporte")
	}

	// Subrutas: el archivo tal cual, sin /index y sin la carpeta de fuentes.
	subs := []string{rel, strings.TrimSuffix(rel, "/index")}
	for _, top := range []string{"src/", "lib/", "dist/"} {
		if s, ok := strings.CutPrefix(rel, top); ok {
			subs = append(subs, s, strings.TrimSuffix(s, "/index"))
		}
	}
	for _, s := range subs {
		if s != "" && s != "index" {
			o.Exact = appendNew(o.Exact, pkg.Name+"/"+s)
		}
	}
	// ¿Lo publica el nombre a secas? Si es la entrada, o la entrada lo reexporta, directamente o por otros archivos.
	entries := pkg.Entries
	if len(entries) == 0 {
		entries = []string{"index", "src/index"}
	}
	if slices.Contains(entries, rel) || rel == "index" || rel == "src/index" {
		o.Exact = appendNew(o.Exact, pkg.Name)
		return ""
	}
	start := make([]string, 0, 3)
	for _, e := range entries[:min(len(entries), 3)] {
		if d := path.Dir(pkg.Path); d != "." {
			e = d + "/" + e
		}
		start = append(start, e)
	}
	if found, renamed := jsReexported(o, start, read); found {
		o.Exact = appendNew(o.Exact, pkg.Name)
		o.namedToo = renamed
	}
	return ""
}

const (
	maxReexportHops  = 4
	maxReexportFiles = 24 // archivos que se siguen buscando quién reexporta el nombre
)

// jsReexported sigue desde las entradas del paquete los `export … from` relativos que llevan el nombre hasta el archivo de o.
// renamed: lo exportado por omisión sale con su nombre (`export { default as Nombre } from`).
func jsReexported(o *Origin, queue []string, read func(string) string) (found, renamed bool) {
	full := trimJSExt(o.Path)
	seen := map[string]bool{}
	for hop := 0; hop < maxReexportHops && len(queue) > 0; hop++ {
		var next []string
		for _, base := range queue {
			if seen[base] || len(seen) >= maxReexportFiles {
				continue
			}
			seen[base] = true
			dir, src := path.Dir(base), ""
			for _, c := range []string{base, base + "/index"} {
				for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".d.ts"} {
					if src = read(c + ext); src != "" {
						dir = path.Dir(c)
						break
					}
				}
				if src != "" {
					break
				}
			}
			for _, m := range jsReexportRE.FindAllStringSubmatch(src, 200) {
				what, spec := m[1], m[2]
				if !strings.HasPrefix(spec, ".") {
					continue
				}
				asName := false
				if what != "*" {
					_, _, named := jsClause(what)
					asName = o.isDefault && named["default"] == o.Name
					if !asName && named[o.Name] != o.Name { // no lo lleva, o lo saca con otro nombre
						continue
					}
				}
				target := trimJSExt(path.Join(dir, spec))
				if target == full || target+"/index" == full {
					// `export *` no lleva lo exportado por omisión.
					if o.isDefault && !asName && what == "*" {
						continue
					}
					return true, asName
				}
				next = append(next, target)
			}
		}
		queue = next
	}
	return false, false
}

func appendNew(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

var (
	jsReexportRE = regexp.MustCompile(`\bexport\s+(?:type\s+)?(\*|\{[^}]*\})\s*from\s*["']([^"'\n]+)["']`)
	jsImportRE   = symbols.JSImportRE // las mismas con las que el índice apunta lo que importa un archivo
	jsExportRE   = symbols.JSExportRE
	jsRequireRE  = symbols.JSRequireRE
	jsNameRE     = regexp.MustCompile(`^(?:type\s+)?([A-Za-z_$][\w$]*)(?:\s*(?:\bas\b|:)\s*([A-Za-z_$][\w$]*))?$`)
	jsStarRE     = regexp.MustCompile(`^\*\s+as\s+([A-Za-z_$][\w$]*)$`)
)

// jsClause parte «Def, { A, B as C }», «* as ns» o «{ A: b }» en sus nombres.
func jsClause(clause string) (def, star string, named map[string]string) {
	named = map[string]string{}
	rest := strings.TrimSpace(clause)
	if i := strings.Index(rest, "{"); i >= 0 {
		body := rest[i+1:]
		if j := strings.Index(body, "}"); j >= 0 {
			body = body[:j]
		}
		for _, part := range strings.Split(body, ",") {
			if m := jsNameRE.FindStringSubmatch(strings.TrimSpace(part)); m != nil {
				local := m[2]
				if local == "" {
					local = m[1]
				}
				named[m[1]] = local
			}
		}
		rest = rest[:i]
	}
	for _, part := range strings.Split(rest, ",") {
		part = strings.TrimSpace(part)
		if m := jsStarRE.FindStringSubmatch(part); m != nil {
			star = m[1]
		} else if m := jsNameRE.FindStringSubmatch(part); m != nil {
			def = m[1]
		}
	}
	return def, star, named
}

// memberLines son las líneas con `ns.name` o `ns?.name`.
func memberLines(masked, ns, name string) []int {
	var out []int
	line := lineCounter(masked)
	eachWord(masked, ns, func(at int) {
		rest := strings.TrimLeft(masked[at+len(ns):], " \t\n")
		rest, dot := strings.CutPrefix(rest, ".")
		if !dot {
			rest, dot = strings.CutPrefix(strings.TrimLeft(masked[at+len(ns):], " \t\n"), "?.")
		}
		if !dot {
			return
		}
		rest = strings.TrimLeft(rest, " \t\n")
		if strings.HasPrefix(rest, name) && (len(rest) == len(name) || !isIdent(rest[len(name)])) {
			out = append(out, line(at))
		}
	})
	return out
}

// maxEntries son las entradas de un package.json que se miran: exports puede traer miles.
const maxEntries = 32

// jsUses busca en un archivo JavaScript o TypeScript de otro proyecto. pkgs son sus package.json.
func jsUses(o *Origin, pkgs []jsPkg, file, raw string) (File, bool) {
	own, _ := nearest(file, pkgs, func(p jsPkg) string { return p.Path })
	if own.Name == o.Dist || !strings.Contains(raw, o.Package) {
		return File{}, false
	}
	src := symbols.Normalize([]byte(raw))
	masked := symbols.Mask(symbols.LangOf(file), src)
	res := newFound(src)

	type stmt struct {
		clause, spec string
		require      bool
		export       bool
		at           int
	}
	var stmts []stmt
	var spans [][2]int
	for i, re := range []*regexp.Regexp{jsImportRE, jsExportRE, jsRequireRE} {
		for _, m := range re.FindAllStringSubmatchIndex(src, 500) {
			if masked[m[0]] != src[m[0]] { // dentro de un comentario o de una cadena
				continue
			}
			spec := src[m[4]:m[5]]
			spans = append(spans, [2]int{m[0], m[1]})
			if !o.within(spec) {
				continue
			}
			stmts = append(stmts, stmt{clause: src[m[2]:m[3]], spec: spec, export: i == 1, require: i == 2, at: m[0]})
		}
	}
	if len(stmts) == 0 {
		return File{}, false
	}
	// Las sentencias vienen ordenadas por forma (import, export, require), no por su sitio: el contador vale en los dos sentidos.
	at := lineCounter(src)
	alone := func(name string) []int {
		return res.search("bare "+name, func() []int { return bare(masked, name, spans) })
	}
	for _, s := range stmts {
		exact := o.exact(s.spec)
		line := at(s.at)
		res.imported(line)
		add := func(lines []int, sure bool) {
			if sure && exact && !o.Member {
				res.sure = append(res.sure, lines...)
				return
			}
			if len(lines) > 0 && !exact {
				res.doubt("importa «" + s.spec + "», y no consta que desde ahí se publique este nombre")
			}
			res.maybe = append(res.maybe, lines...)
		}
		def, star, named := jsClause(s.clause)
		if s.require && def != "" { // const x = require("p")
			star, def = def, ""
		}
		if s.export {
			if _, ok := named[o.Name]; ok && (!o.isDefault || o.namedToo) {
				add([]int{at(s.at + strings.Index(src[s.at:], o.Name))}, true)
			}
			continue
		}
		member := func(ns string, sure bool) {
			add(res.search("member "+ns, func() []int { return memberLines(masked, ns, o.Name) }), sure)
		}
		if local, ok := named[o.Name]; ok && (!o.isDefault || o.namedToo) {
			add(alone(local), true)
		}
		if local, ok := named["default"]; ok && o.isDefault {
			add(alone(local), true)
		}
		if def != "" {
			if o.isDefault {
				add(alone(def), true)
			} else {
				member(def, false)
			}
		}
		if star != "" {
			member(star, !o.isDefault)
		}
	}
	if o.Member {
		res.maybe = append(res.maybe, members(masked, o.Name, spans)...)
		res.doubt("es un método: sin analizar tipos no se sabe sobre qué valor se llama")
	}
	// La dependencia puede estar en el package.json del archivo o en el de una carpeta de encima (espacios de trabajo).
	declared := ""
	for _, p := range pkgs {
		if _, above := nearest(file, []jsPkg{p}, func(p jsPkg) string { return p.Path }); !above {
			continue
		}
		if v, ok := p.Deps[o.Dist]; ok {
			declared = p.Path
			if strings.HasPrefix(v, "npm:") {
				res.doubt("su package.json apunta ese nombre a otro paquete (npm:)")
			}
		}
	}
	return res.file(o, declared)
}
