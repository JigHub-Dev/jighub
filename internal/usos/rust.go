package usos

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/symbols"
)

// cargo es lo que se lee de un Cargo.toml.
type cargo struct {
	Path string
	Name string            // [package] name
	Lib  string            // [lib] name
	Deps map[string]string // cómo se llama en el código -> paquete
}

var (
	tomlKeyRE     = regexp.MustCompile(`^\s*"?([A-Za-z0-9_-]+)"?\s*(\.[\w-]+)?\s*=\s*(.*)$`)
	tomlStringRE  = regexp.MustCompile(`^["']([^"']*)["']`)
	tomlPackageRE = regexp.MustCompile(`\bpackage\s*=\s*["']([^"']+)["']`)
)

func crateIdent(s string) string { return strings.ReplaceAll(s, "-", "_") }

func parseCargo(at, src string) cargo {
	c := cargo{Path: at, Deps: map[string]string{}}
	section, dep := "", ""
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[") {
			section, dep = strings.Trim(t, "[] "), ""
			// [dependencies.nombre]
			if i := strings.LastIndex(section, "dependencies."); i >= 0 {
				dep = strings.Trim(section[i+len("dependencies."):], `"`)
				c.Deps[crateIdent(dep)] = dep
			}
			continue
		}
		m := tomlKeyRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key, value := m[1], m[3]
		str := func() string {
			if s := tomlStringRE.FindStringSubmatch(value); s != nil {
				return s[1]
			}
			return ""
		}
		switch {
		case dep != "":
			if key == "package" {
				c.Deps[crateIdent(dep)] = str()
			}
		case section == "package" && key == "name":
			c.Name = str()
		case section == "lib" && key == "name":
			c.Lib = str()
		case strings.HasSuffix(section, "dependencies"):
			pkg := key
			if p := tomlPackageRE.FindStringSubmatch(value); p != nil {
				pkg = p[1]
			}
			c.Deps[crateIdent(key)] = pkg
		}
	}
	return c
}

// rustOrigin completa o con el crate y el módulo de def. read lee un archivo del mismo proyecto ("" si no está).
func rustOrigin(o *Origin, crates []cargo, defSrc string, read func(string) string) string {
	named := slices.DeleteFunc(slices.Clone(crates), func(c cargo) bool { return c.Name == "" })
	crate, found := nearest(o.Path, named, func(c cargo) string { return c.Path })
	if !found {
		return "No hay un Cargo.toml con [package] encima de su carpeta."
	}
	base := path.Dir(crate.Path)
	rel, ok := strings.CutPrefix(relDir(base, o.Path), "src/")
	if !ok || strings.HasPrefix(rel, "bin/") {
		return "No está en la biblioteca del crate (src/): otro proyecto no puede usarlo."
	}
	join := func(p string) string {
		if base == "." {
			return p
		}
		return base + "/" + p
	}
	lib := read(join("src/lib.rs"))
	if lib == "" {
		return "Su crate es solo un programa (no tiene src/lib.rs): otro proyecto no puede usarlo."
	}
	if !o.Member && o.Kind != symbols.KindMacro {
		lines := strings.Split(symbols.Normalize([]byte(defSrc)), "\n")
		if o.Line >= 1 && o.Line <= len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[o.Line-1]), "pub ") {
			return "No es pub: Rust no deja usarlo desde fuera de su crate."
		}
	}
	o.Dist = crate.Name
	o.Package = crateIdent(crate.Name)
	if crate.Lib != "" {
		o.Package = crateIdent(crate.Lib)
	}
	mod := strings.Split(strings.TrimSuffix(rel, ".rs"), "/")
	if last := mod[len(mod)-1]; last == "mod" || (len(mod) == 1 && (last == "lib" || last == "main")) {
		mod = mod[:len(mod)-1]
	}
	spec := strings.Join(append([]string{o.Package}, mod...), "::")
	o.Exact = []string{spec}
	if o.Kind == symbols.KindMacro {
		o.Exact = appendNew(o.Exact, o.Package)
	}
	// Reexportado por un módulo de encima, hasta la raíz: `pub use modulo::nombre;`. De abajo arriba, así vale en cadena.
	if len(mod) > 0 && !o.Member {
		published := map[string]bool{strings.Join(mod, "::"): true}
		for i := len(mod) - 1; i >= 0 && i >= len(mod)-maxReexportHops; i-- {
			src := lib
			if i > 0 {
				at := "src/" + strings.Join(mod[:i], "/")
				if src = read(join(at + "/mod.rs")); src == "" {
					src = read(join(at + ".rs"))
				}
			}
			// La raíz se mira siempre, aunque el módulo esté muy hondo.
			rustReexport(o, mod[:i], src, published)
		}
		if len(mod) > maxReexportHops {
			rustReexport(o, nil, lib, published)
		}
	}
	return ""
}

// rustReexport añade here a published si su archivo (src) saca con `pub use` el nombre de un módulo que ya lo publica.
func rustReexport(o *Origin, here []string, src string, published map[string]bool) {
	for _, u := range rustUseTrees(symbols.Mask(symbols.Rust, src)) {
		if !u.pub || len(u.segs) == 0 {
			continue
		}
		last := u.segs[len(u.segs)-1]
		if last != "*" && (last != o.Name || u.alias != "") {
			continue
		}
		segs := u.segs[:len(u.segs)-1]
		from := slices.Clone(here)
		switch {
		case len(segs) > 0 && segs[0] == "crate":
			from, segs = nil, segs[1:]
		case len(segs) > 0 && segs[0] == "self":
			segs = segs[1:]
		}
		for len(segs) > 0 && segs[0] == "super" && len(from) > 0 {
			from, segs = from[:len(from)-1], segs[1:]
		}
		if !published[strings.Join(append(from, segs...), "::")] {
			continue
		}
		published[strings.Join(here, "::")] = true
		o.Exact = appendNew(o.Exact, strings.Join(append([]string{o.Package}, here...), "::"))
	}
}

// Topes al desplegar los `use`: sentencias resultantes, tramos de un camino y alias con que un Cargo.toml llama a un crate.
const (
	maxRustUses    = 2000
	maxRustSegs    = 32
	maxRustAliases = 16
)

var rustUseRE = regexp.MustCompile(`(?m)^[ \t]*(pub(?:[ \t]*\([^)]*\))?[ \t]+)?use[ \t\n]+([^;]+);`)

// rustUse es un nombre traído con use: su camino y, si lo renombra, el alias.
type rustUse struct {
	segs  []string
	alias string
	pub   bool
	at    int
}

// rustUseTrees despliega las sentencias use: `a::{b, c as d, e::*}` son tres.
func rustUseTrees(masked string) []rustUse {
	var out []rustUse
	for _, m := range rustUseRE.FindAllStringSubmatchIndex(masked, 500) {
		pub := m[2] >= 0 && strings.TrimSpace(masked[m[2]:m[3]]) == "pub"
		var walk func(prefix []string, tree string, depth int)
		walk = func(prefix []string, tree string, depth int) {
			tree = strings.TrimSpace(tree)
			if tree == "" || depth > 8 || len(out) >= maxRustUses {
				return
			}
			if i := strings.Index(tree, "{"); i >= 0 {
				// El camino común se arma una vez: hacerlo por cada elemento de las llaves eran tramos × elementos.
				base := append(slices.Clone(prefix), rustSegs(tree[:i])...)
				if len(base) > maxRustSegs {
					return
				}
				body := tree[i+1:]
				if j := strings.LastIndex(body, "}"); j >= 0 {
					body = body[:j]
				}
				level, start := 0, 0
				for k := 0; k <= len(body) && len(out) < maxRustUses; k++ {
					switch {
					case k == len(body) || (body[k] == ',' && level == 0):
						walk(base, body[start:k], depth+1)
						start = k + 1
					case body[k] == '{':
						level++
					case body[k] == '}':
						level--
					}
				}
				return
			}
			f := strings.Fields(tree)
			alias := ""
			if len(f) >= 3 && f[len(f)-2] == "as" {
				alias, tree = f[len(f)-1], strings.Join(f[:len(f)-2], "")
			}
			segs := append(slices.Clone(prefix), rustSegs(tree)...)
			if len(segs) > 1 && segs[len(segs)-1] == "self" {
				segs = segs[:len(segs)-1]
			}
			if len(segs) > 0 && len(segs) <= maxRustSegs {
				out = append(out, rustUse{segs: segs, alias: alias, pub: pub, at: m[0]})
			}
		}
		walk(nil, masked[m[4]:m[5]], 0)
	}
	return out
}

func rustSegs(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "::") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// rustUses busca en un archivo Rust de otro proyecto. crates son sus Cargo.toml.
func rustUses(o *Origin, crates []cargo, file, raw string) (File, bool) {
	own, _ := nearest(file, crates, func(c cargo) string { return c.Path })
	if own.Name == o.Dist {
		return File{}, false
	}
	// Cómo se llama el crate en este código: su nombre o el alias con que lo declara.
	aliases, declared := []string{o.Package}, ""
	for _, c := range crates {
		if _, above := nearest(file, []cargo{c}, func(c cargo) string { return c.Path }); !above {
			continue
		}
		for alias, pkg := range c.Deps {
			if pkg == o.Dist {
				declared = c.Path
				if alias != crateIdent(o.Dist) && len(aliases) < maxRustAliases {
					aliases = appendNew(aliases, alias)
				}
			}
		}
	}
	if !slices.ContainsFunc(aliases, func(a string) bool { return strings.Contains(raw, a) }) {
		return File{}, false
	}
	src := symbols.Normalize([]byte(raw))
	masked := symbols.Mask(symbols.Rust, src)
	res := newFound(src)
	var spans [][2]int
	for _, m := range rustUseRE.FindAllStringIndex(masked, 500) {
		spans = append(spans, [2]int{m[0], m[1]})
	}
	spec := func(segs []string) string {
		return strings.Join(append([]string{o.Package}, segs[1:]...), "::")
	}
	add := func(lines []int, at string) {
		if o.exact(at) && !o.Member {
			res.sure = append(res.sure, lines...)
			return
		}
		if len(lines) > 0 && !o.exact(at) {
			res.doubt("usa «" + at + "», y no consta que desde ahí se publique este nombre")
		}
		res.maybe = append(res.maybe, lines...)
	}
	imported := false
	at := lineCounter(src)
	alone := func(name string) []int {
		return res.search("bare "+name, func() []int { return bare(masked, name, spans) })
	}
	through := func(prefix string) []int {
		return res.search("path "+prefix, func() []int { return pathUses(masked, prefix, o.Name, spans) })
	}
	for _, u := range rustUseTrees(masked) {
		if !slices.Contains(aliases, u.segs[0]) {
			continue
		}
		imported = true
		res.imported(at(u.at))
		last, parent := u.segs[len(u.segs)-1], u.segs[:len(u.segs)-1]
		local := u.alias
		if local == "" {
			local = last
		}
		switch {
		case last == "*":
			if len(parent) > 0 && o.exact(spec(parent)) && !o.Member {
				res.doubt("lo importa con *: el nombre suelto puede ser de otra cosa")
				res.maybe = append(res.maybe, alone(o.Name)...)
			}
		case last == o.Name && len(parent) > 0:
			if u.pub {
				add([]int{at(u.at)}, spec(parent))
			}
			add(alone(local), spec(parent))
		default: // un módulo: después se escribe modulo::nombre
			whole := spec(u.segs)
			for _, e := range o.Exact {
				tail := ""
				if e != whole {
					t, ok := strings.CutPrefix(e, whole+"::")
					if !ok {
						continue
					}
					tail = "::" + t
				}
				add(through(local+tail), e)
			}
		}
	}
	// Caminos escritos enteros, sin use.
	for _, a := range aliases {
		for _, e := range o.Exact {
			full := a + strings.TrimPrefix(e, o.Package)
			if lines := through(full); len(lines) > 0 {
				imported = true
				res.imported(lines[0])
				add(lines, e)
			}
		}
	}
	if !imported {
		return File{}, false
	}
	if o.Member {
		res.maybe = append(res.maybe, members(masked, o.Name, spans)...)
		line := lineCounter(masked)
		eachWord(masked, o.Name, func(off int) {
			if !inSpans(spans, off) && before(masked, off) == ':' {
				res.maybe = append(res.maybe, line(off))
			}
		})
		res.doubt("es un método: sin analizar tipos no se sabe sobre qué valor se llama")
	}
	return res.file(o, declared)
}

// pathUses son las líneas donde aparece `prefix::name`, fuera de skip.
func pathUses(masked, prefix, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, prefix+"::"+name, func(at int) {
		if !inSpans(skip, at) && before(masked, at) != ':' {
			out = append(out, line(at))
		}
	})
	return out
}
