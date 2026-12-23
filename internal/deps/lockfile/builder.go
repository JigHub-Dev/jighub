package lockfile

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type entry struct {
	name, version string
	direct, dev   bool
	deps          []int
	license       string
}

type pkgKey struct{ name, version string }

// builder acumula los paquetes de un archivo sin repetirlos y aplica los topes. Un paquete se nombra por su índice;
// -1 es "no está" (inválido o fuera del tope) y todos los métodos lo aceptan.
type builder struct {
	entries   []entry
	ids       map[pkgKey]int
	byName    map[string][]int
	edges     map[[2]int]struct{}
	tries     int // intentos de arista: acota el trabajo aunque se repitan
	truncated bool
}

func newBuilder() *builder {
	return &builder{ids: map[pkgKey]int{}, byName: map[string][]int{}, edges: map[[2]int]struct{}{}}
}

// add apunta name@version. Si ya estaba, es de desarrollo solo si todas sus apariciones lo son.
func (b *builder) add(name, version string, dev bool) int {
	if !validToken(name, maxName) || !validToken(version, maxVersion) || strings.ContainsRune(version, '@') {
		return -1
	}
	k := pkgKey{name, version}
	if i, ok := b.ids[k]; ok {
		b.entries[i].dev = b.entries[i].dev && dev
		return i
	}
	if len(b.entries) >= maxPackages {
		b.truncated = true
		return -1
	}
	i := len(b.entries)
	b.entries = append(b.entries, entry{name: name, version: version, dev: dev})
	b.ids[k] = i
	b.byName[name] = append(b.byName[name], i)
	return i
}

func validToken(s string, max int) bool {
	if s == "" || len(s) > max || !utf8.ValidString(s) {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func (b *builder) find(name, version string) int {
	if i, ok := b.ids[pkgKey{name, version}]; ok {
		return i
	}
	return -1
}

func (b *builder) direct(i int) {
	if i >= 0 {
		b.entries[i].direct = true
	}
}

// edge apunta que from depende de to. Devuelve false cuando ya no caben más aristas.
func (b *builder) edge(from, to int) bool {
	if from < 0 || to < 0 || from == to {
		return true
	}
	if b.tries >= maxEdges {
		b.truncated = true
		return false
	}
	b.tries++
	k := [2]int{from, to}
	if _, ok := b.edges[k]; ok {
		return true
	}
	b.edges[k] = struct{}{}
	b.entries[from].deps = append(b.entries[from].deps, to)
	return true
}

// edgeName enlaza from con todas las versiones de name (formatos que no dicen cuál).
func (b *builder) edgeName(from int, name string) {
	if from < 0 {
		return
	}
	for _, to := range b.byName[name] {
		if !b.edge(from, to) {
			return
		}
	}
}

// eachNamed recorre las versiones de name, gastando del mismo presupuesto que las aristas.
func (b *builder) eachNamed(name string, fn func(int)) {
	for _, i := range b.byName[name] {
		if b.tries >= maxEdges {
			b.truncated = true
			return
		}
		b.tries++
		fn(i)
	}
}

func (b *builder) directName(name string) { b.eachNamed(name, b.direct) }

// inferDirect marca como directos los paquetes que nadie requiere: solo el proyecto puede haberlos traído. Es una cota
// inferior (un directo que además requiere otro paquete queda sin marcar). Con aristas recortadas no se infiere nada.
func (b *builder) inferDirect() {
	if b.truncated {
		return
	}
	required := make([]bool, len(b.entries))
	for _, e := range b.entries {
		for _, d := range e.deps {
			required[d] = true
		}
	}
	for i := range b.entries {
		if !required[i] {
			b.entries[i].direct = true
		}
	}
}

// markDev deja como de desarrollo lo que se alcanza desde las raíces de desarrollo y no desde las de producción.
func (b *builder) markDev(prodRoots, devRoots []int) {
	prod, dev := b.reach(prodRoots), b.reach(devRoots)
	for i := range b.entries {
		b.entries[i].dev = !prod[i] && dev[i]
	}
}

func (b *builder) reach(roots []int) []bool {
	seen := make([]bool, len(b.entries))
	var queue []int
	visit := func(i int) {
		if i >= 0 && !seen[i] {
			seen[i] = true
			queue = append(queue, i)
		}
	}
	for _, r := range roots {
		visit(r)
	}
	for n := 0; n < len(queue); n++ {
		for _, d := range b.entries[queue[n]].deps {
			visit(d)
		}
	}
	return seen
}

func (b *builder) file(ecosystem string) File {
	labels := make([]string, len(b.entries))
	for i, e := range b.entries {
		labels[i] = e.name + "@" + e.version
	}
	pkgs := make([]Package, 0, len(b.entries))
	for _, e := range b.entries {
		var requires []string
		for _, d := range e.deps {
			requires = append(requires, labels[d])
		}
		slices.Sort(requires)
		pkgs = append(pkgs, Package{Ecosystem: ecosystem, Name: e.name, Version: e.version, Direct: e.direct, Dev: e.dev, Requires: requires, License: e.license})
	}
	slices.SortFunc(pkgs, func(x, y Package) int {
		return cmp.Or(strings.Compare(x.Name, y.Name), strings.Compare(x.Version, y.Version))
	})
	return File{Ecosystem: ecosystem, Packages: pkgs, Truncated: b.truncated}
}

// eachLine recorre las líneas sin el fin de línea, mirando ctx cada tanto.
func eachLine(ctx context.Context, data []byte, fn func(string)) error {
	for n := 0; len(data) > 0; n++ {
		if n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		fn(strings.TrimSuffix(string(line), "\r"))
	}
	return nil
}

// indentOf separa la sangría (en espacios) del resto de la línea.
func indentOf(line string) (int, string) {
	rest := strings.TrimLeft(line, " ")
	return len(line) - len(rest), strings.TrimRight(rest, " \t")
}

// unquote lee la cadena entre comillas con la que empieza s y devuelve lo que sigue.
func unquote(s string) (inner, rest string, ok bool) {
	if s == "" || (s[0] != '"' && s[0] != '\'') {
		return "", "", false
	}
	q := s[0]
	var sb strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if q == '"' && c == '\\' && i+1 < len(s) {
			i++
			sb.WriteByte(s[i])
			continue
		}
		if c == q {
			if q == '\'' && i+1 < len(s) && s[i+1] == '\'' { // '' es una comilla en YAML
				sb.WriteByte('\'')
				i++
				continue
			}
			return sb.String(), s[i+1:], true
		}
		sb.WriteByte(c)
	}
	return "", "", false
}

// registryVersion descarta lo que no es una versión de registro (rutas, URL, protocolos como file: o git+ssh:).
func registryVersion(v string) bool { return v != "" && !strings.ContainsAny(v, ":/") }
