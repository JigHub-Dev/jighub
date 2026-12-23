package usos

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/symbols"
)

var (
	pyNameRE  = regexp.MustCompile(`(?m)^\s*name\s*=\s*["']?([A-Za-z0-9][A-Za-z0-9._-]*)`)
	pySetupRE = regexp.MustCompile(`\bname\s*=\s*["']([A-Za-z0-9][A-Za-z0-9._-]*)["']`)
	pyFromRE  = symbols.PyFromRE // las mismas con las que el índice apunta lo que importa un archivo
	pyPlainRE = symbols.PyImportRE
	pyItemRE  = regexp.MustCompile(`^([\w.]+|\*)(?:[ \t]+as[ \t]+(\w+))?$`)
)

// pyDist normaliza el nombre de una distribución: Mi_Paquete.x y mi-paquete-x son el mismo.
func pyDist(s string) string {
	return strings.NewReplacer("_", "-", ".", "-").Replace(strings.ToLower(s))
}

// manifest es un manifiesto leído; los de Python se miran sobre su texto.
type manifest struct {
	Path string
	Src  string
}

// name es el nombre de la distribución que publica ("" si no lo dice).
func (m manifest) name() string {
	switch path.Base(m.Path) {
	case "pyproject.toml":
		for _, sec := range []string{"[project]", "[tool.poetry]"} {
			if i := strings.Index(m.Src, sec); i >= 0 {
				body := m.Src[i+len(sec):]
				if j := strings.Index(body, "\n["); j >= 0 {
					body = body[:j]
				}
				if n := pyNameRE.FindStringSubmatch(body); n != nil {
					return n[1]
				}
			}
		}
	case "setup.cfg":
		if n := pyNameRE.FindStringSubmatch(m.Src); n != nil {
			return n[1]
		}
	case "setup.py":
		if n := pySetupRE.FindStringSubmatch(m.Src); n != nil {
			return n[1]
		}
	}
	return ""
}

// requires dice si el manifiesto pide la distribución dist (ya normalizada).
func (m manifest) requires(dist string) bool {
	text := pyDist(m.Src)
	q := regexp.QuoteMeta(dist)
	if strings.HasPrefix(path.Base(m.Path), "requirements") || path.Base(m.Path) == "setup.cfg" {
		return regexp.MustCompile(`(?m)^\s*` + q + `\s*(?:\[|=|<|>|!|~|;|@|#|$)`).MatchString(text)
	}
	// En pyproject.toml y setup.py: "nombre>=1" en una lista, o `nombre = "^1"` en la tabla de Poetry.
	if regexp.MustCompile(`["']`+q+`\s*(?:\[|=|<|>|!|~|;|@|["'])`).MatchString(text) && pyDist(m.name()) != dist {
		return true
	}
	return path.Base(m.Path) == "pyproject.toml" && regexp.MustCompile(`(?m)^\s*`+q+`\s*=\s*["'{]`).MatchString(text)
}

// pyOrigin completa o con el módulo Python de def. isPackage dice si una carpeta tiene __init__.py; read lee un archivo del
// mismo proyecto ("" si no está).
func pyOrigin(o *Origin, manifests []manifest, isPackage func(string) bool, read func(string) string) string {
	if strings.HasPrefix(o.Name, "_") && !o.Member {
		return "Empieza por guion bajo: en Python es privado de su módulo."
	}
	dir := path.Dir(o.Path)
	if dir == "." {
		dir = ""
	}
	// La carpeta más alta de la cadena de paquetes (con __init__.py) que sube desde el archivo.
	root := dir
	for n := 0; root != "" && isPackage(root) && n < 20; n++ {
		if root = path.Dir(root); root == "." {
			root = ""
		}
	}
	rel := strings.TrimSuffix(relDir(root, o.Path), ".py")
	rel = strings.TrimSuffix(strings.TrimSuffix(rel, "__init__"), "/")
	if root == dir { // sin __init__.py: módulo suelto o paquete sin declarar
		rel = strings.TrimPrefix(strings.TrimSuffix(o.Path, ".py"), "src/")
		o.Doubt = append(o.Doubt, "su carpeta no tiene __init__.py: no consta cómo se importa")
	}
	if rel == "" {
		return "No se sabe con qué nombre de módulo se importa."
	}
	parts := strings.Split(rel, "/")
	module := strings.Join(parts, ".")
	o.Package, o.Exact = parts[0], []string{module}
	o.Dist = pyDist(parts[0])
	named := slices.DeleteFunc(slices.Clone(manifests), func(m manifest) bool { return m.name() == "" })
	if m, ok := nearest(o.Path, named, func(m manifest) string { return m.Path }); ok {
		o.Dist = pyDist(m.name())
	}
	// Reexportado por el __init__.py de un paquete de encima: `from .sub import nombre`.
	for i := len(parts) - 1; i > 0 && i >= len(parts)-3 && !o.Member; i-- {
		parent := strings.Join(parts[:i], "/")
		if root != "" {
			parent = root + "/" + parent
		}
		src := read(parent + "/__init__.py")
		for _, m := range pyFromRE.FindAllStringSubmatch(symbols.Mask(symbols.Python, src), 200) {
			from := m[1]
			if tail, ok := strings.CutPrefix(from, "."); ok {
				from = strings.Join(parts[:i], ".") + "." + strings.TrimPrefix(tail, ".")
			}
			if !slices.Contains(o.Exact, from) { // de abajo arriba: un paquete puede reexportar lo que otro ya reexportó
				continue
			}
			for _, it := range pyItems(m[2]) {
				if it[0] == "*" || (it[0] == o.Name && (it[1] == "" || it[1] == o.Name)) {
					o.Exact = appendNew(o.Exact, strings.Join(parts[:i], "."))
				}
			}
		}
	}
	return ""
}

// pyItems parte «a, b as c» o «(a,\n b)» en pares nombre y alias.
func pyItems(list string) [][2]string {
	var out [][2]string
	for part := range strings.SplitSeq(strings.Trim(strings.TrimSpace(list), "()"), ",") {
		if len(out) >= maxImportsRead {
			break
		}
		if m := pyItemRE.FindStringSubmatch(strings.Join(strings.Fields(strings.ReplaceAll(part, `\`, " ")), " ")); m != nil {
			out = append(out, [2]string{m[1], m[2]})
		}
	}
	return out
}

// pyUses busca en un archivo Python de otro proyecto. manifests son los suyos.
func pyUses(o *Origin, manifests []manifest, raw string) (File, bool) {
	if !strings.Contains(raw, o.Package) {
		return File{}, false
	}
	src := symbols.Normalize([]byte(raw))
	masked := symbols.Mask(symbols.Python, src)
	res := newFound(src)
	var spans [][2]int
	type ns struct{ local, spec string } // `local.` alcanza lo que hay bajo spec
	var spaces []ns
	imported := false

	add := func(lines []int, spec string) {
		if o.exact(spec) && !o.Member {
			res.sure = append(res.sure, lines...)
			return
		}
		if len(lines) > 0 && !o.exact(spec) {
			res.doubt("importa de «" + spec + "», y no consta que desde ahí se publique este nombre")
		}
		res.maybe = append(res.maybe, lines...)
	}
	type from struct {
		spec  string
		items [][2]string
	}
	var froms []from
	at := lineCounter(src)
	items := 0 // lo importado que se sigue, entre todas las sentencias
	for _, m := range pyFromRE.FindAllStringSubmatchIndex(masked, 500) {
		spans = append(spans, [2]int{m[0], m[1]})
		spec := masked[m[2]:m[3]]
		if !o.within(spec) {
			continue
		}
		imported = true
		res.imported(at(m[0]))
		names := pyItems(masked[m[4]:m[5]])
		names = names[:min(len(names), 2*maxImportsRead-items)]
		items += len(names)
		froms = append(froms, from{spec, names})
	}
	taken := map[ns]bool{}
	for _, m := range pyPlainRE.FindAllStringSubmatchIndex(masked, 500) {
		spans = append(spans, [2]int{m[0], m[1]})
		for _, it := range pyItems(masked[m[2]:m[3]]) {
			if !o.within(it[0]) {
				continue
			}
			imported = true
			res.imported(at(m[0]))
			local := it[1]
			if local == "" {
				local = it[0]
			}
			if x := (ns{local, it[0]}); !taken[x] && len(spaces) < maxImportsRead {
				taken[x] = true
				spaces = append(spaces, x)
			}
		}
	}
	if !imported {
		return File{}, false
	}
	alone := func(name string) []int {
		return res.search("bare "+name, func() []int { return bare(masked, name, spans) })
	}
	under := func(prefix string) []int {
		return res.search("dot "+prefix, func() []int { return dotted(masked, prefix, o.Name, spans) })
	}
	for _, f := range froms {
		for _, it := range f.items {
			name, local := it[0], it[1]
			if local == "" {
				local = name
			}
			switch {
			case name == "*":
				if o.exact(f.spec) && !o.Member {
					res.doubt("importa con *: el nombre suelto puede ser de otra cosa")
					res.maybe = append(res.maybe, alone(o.Name)...)
				}
			case name == o.Name:
				add(alone(local), f.spec)
			default: // puede ser un submódulo: from paquete import modulo
				if sub := f.spec + "." + name; o.within(sub) {
					if x := (ns{local, sub}); !taken[x] && len(spaces) < 2*maxImportsRead {
						taken[x] = true
						spaces = append(spaces, x)
					}
				}
			}
		}
	}
	for _, s := range spaces {
		for _, spec := range o.Exact {
			tail := ""
			if spec != s.spec {
				t, ok := strings.CutPrefix(spec, s.spec+".")
				if !ok {
					continue
				}
				tail = "." + t
			}
			add(under(s.local+tail), spec)
		}
		if !o.exact(s.spec) {
			add(under(s.local), s.spec)
		}
	}
	if o.Member {
		res.maybe = append(res.maybe, members(masked, o.Name, spans)...)
		res.doubt("es un método: sin analizar tipos no se sabe sobre qué valor se llama")
	}
	declared := ""
	for _, m := range manifests {
		if m.requires(o.Dist) {
			declared = m.Path
			break
		}
	}
	return res.file(o, declared)
}

// dotted son las líneas donde aparece `prefix.name`, fuera de skip.
func dotted(masked, prefix, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	full := prefix + "." + name
	eachWord(masked, full, func(at int) {
		if !inSpans(skip, at) && before(masked, at) != '.' {
			out = append(out, line(at))
		}
	})
	return out
}
