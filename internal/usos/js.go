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
		if e != "" {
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
	// ¿Lo publica el nombre a secas? Si es la entrada, o la entrada lo reexporta (un solo salto).
	entries := pkg.Entries
	if len(entries) == 0 {
		entries = []string{"index", "src/index"}
	}
	if slices.Contains(entries, rel) || rel == "index" || rel == "src/index" {
		o.Exact = appendNew(o.Exact, pkg.Name)
		return ""
	}
	for _, e := range entries[:min(len(entries), 3)] {
		base := e
		if d := path.Dir(pkg.Path); d != "." {
			base = d + "/" + e
		}
		for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".d.ts"} {
			src := read(base + ext)
			if src == "" {
				continue
			}
			for _, m := range jsReexportRE.FindAllStringSubmatch(src, 200) {
				what, spec := m[1], m[2]
				if !strings.HasPrefix(spec, ".") || (what != "*" && !regexp.MustCompile(`\b`+name+`\b`).MatchString(what)) {
					continue
				}
				target := path.Join(path.Dir(base), spec)
				full := trimJSExt(o.Path)
				if target = trimJSExt(target); target == full || target+"/index" == full {
					o.Exact = appendNew(o.Exact, pkg.Name)
					return ""
				}
			}
			break
		}
	}
	return ""
}

func appendNew(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

var (
	jsReexportRE = regexp.MustCompile(`\bexport\s+(?:type\s+)?(\*|\{[^}]*\})\s*from\s*["']([^"'\n]+)["']`)
	jsImportRE   = regexp.MustCompile(`\bimport\s+(?:type\s+)?([^'";()]*?)\s*\bfrom\s*["']([^"'\n]+)["']`)
	jsExportRE   = regexp.MustCompile(`\bexport\s+(?:type\s+)?(\*(?:\s+as\s+[\w$]+)?|\{[^}]*\})\s*from\s*["']([^"'\n]+)["']`)
	jsRequireRE  = regexp.MustCompile(`\b(?:const|let|var)\s+(\{[^}]*\}|[A-Za-z_$][\w$]*)\s*=\s*(?:await\s+)?(?:require|import)\s*\(\s*["']([^"'\n]+)["']\s*\)`)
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
	for _, s := range stmts {
		exact := o.exact(s.spec)
		line := lineAt(src, s.at)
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
			if _, ok := named[o.Name]; ok && !o.isDefault {
				add([]int{lineAt(src, s.at+strings.Index(src[s.at:], o.Name))}, true)
			}
			continue
		}
		member := func(ns string, sure bool) {
			var lines []int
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
				if strings.HasPrefix(rest, o.Name) && (len(rest) == len(o.Name) || !isIdent(rest[len(o.Name)])) {
					lines = append(lines, lineAt(masked, at))
				}
			})
			add(lines, sure)
		}
		if local, ok := named[o.Name]; ok && !o.isDefault {
			add(bare(masked, local, spans), true)
		}
		if local, ok := named["default"]; ok && o.isDefault {
			add(bare(masked, local, spans), true)
		}
		if def != "" {
			if o.isDefault {
				add(bare(masked, def, spans), true)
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
