package usos

// PHP. Un nombre se publica como `Espacio\Nombre`; quien lo usa lo trae con `use`, lo escribe entero o está en el mismo
// espacio de nombres. La dependencia es el `require` de composer.json con el nombre del paquete que lo publica.

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

const famPHP = "php"

var phpFamily = family{
	langs:     []string{symbols.PHP},
	manifests: []string{"composer.json"},
	mayImport: []string{"use ", `\`},
	origin:    phpOrigin,
	analyzer:  phpAnalyzer,
	external:  phpExternal,
	brought:   phpBrought,
	public:    func(_, _, _ string) bool { return true },
}

var (
	phpNamespaceRE = regexp.MustCompile(`(?m)^[ \t]*(?:<\?php[ \t]+)?namespace[ \t]+([A-Za-z_][\w\\]*)`)
	phpUseRE       = regexp.MustCompile(`(?m)^[ \t]*use[ \t]+(?:(?:function|const)[ \t]+)?([^;()$]+);`)
	phpItemRE      = regexp.MustCompile(`^(?:(?:function|const)\s+)?\\?([A-Za-z_][\w\\]*)(?:\s+as\s+([A-Za-z_]\w*))?$`)
)

type phpUse struct {
	spec, alias string
	from, to    int
}

func (u phpUse) local() string {
	if u.alias != "" {
		return u.alias
	}
	return u.spec[strings.LastIndexByte(u.spec, '\\')+1:]
}

// phpUseStatements lee los `use`, también los agrupados (`use A\B\{C, D as E};`).
func phpUseStatements(masked string) []phpUse {
	var out []phpUse
	for _, m := range phpUseRE.FindAllStringSubmatchIndex(masked, maxImportsRead) {
		body, prefix := masked[m[2]:m[3]], ""
		if head, rest, grouped := strings.Cut(body, "{"); grouped {
			prefix = strings.TrimPrefix(strings.TrimSpace(head), `\`)
			body, _, _ = strings.Cut(rest, "}")
		}
		for item := range strings.SplitSeq(body, ",") {
			if len(out) >= maxImportsRead {
				return out
			}
			if it := phpItemRE.FindStringSubmatch(strings.TrimSpace(item)); it != nil {
				out = append(out, phpUse{spec: prefix + it[1], alias: it[2], from: m[0], to: m[1]})
			}
		}
	}
	return out
}

// phpPackage es lo que se lee de un composer.json.
type phpPackage struct {
	path, name string
	requires   []string
}

func phpPackages(manifests []manifest) []phpPackage {
	var out []phpPackage
	for _, m := range manifests {
		var v struct {
			Name    string          `json:"name"`
			Require json.RawMessage `json:"require"`
			Dev     json.RawMessage `json:"require-dev"`
		}
		if json.Unmarshal([]byte(m.Src), &v) != nil {
			continue
		}
		p := phpPackage{path: m.Path, name: strings.ToLower(v.Name)}
		for _, raw := range []json.RawMessage{v.Require, v.Dev} {
			var deps map[string]any
			if json.Unmarshal(raw, &deps) == nil { // composer escribe [] por un objeto vacío
				for name := range deps {
					p.requires = append(p.requires, strings.ToLower(name))
				}
			}
		}
		out = append(out, p)
	}
	return out
}

func phpOrigin(o *Origin, manifests []manifest, defSrc string) string {
	words := sigWords(o.sig)
	if slices.Contains(words, "private") {
		return "Es privado: nada fuera de su clase puede usarlo."
	}
	_, masked := maskedSource(o.Path, defSrc)
	ns, types := "", o.scope
	if m := phpNamespaceRE.FindStringSubmatch(masked); m != nil {
		ns = m[1]
		if o.scope == ns || strings.HasPrefix(o.scope, ns+".") {
			types = strings.TrimPrefix(strings.TrimPrefix(o.scope, ns), ".")
		}
	}
	if ns == "" {
		return "No está en un espacio de nombres: no se sabe cómo lo cargaría otro proyecto."
	}
	o.scope, o.Package, o.Member = types, ns, types != ""
	o.word = ns[strings.LastIndexByte(ns, '\\')+1:]
	full := ns + `\` + o.Name
	if types != "" {
		full = ns + `\` + types + "::" + o.Name
	}
	o.Exact = []string{full}
	named := slices.DeleteFunc(phpPackages(manifests), func(p phpPackage) bool { return p.name == "" })
	if p, ok := nearest(o.Path, named, func(p phpPackage) string { return p.path }); ok {
		o.Dist = p.name
	} else {
		o.Doubt = append(o.Doubt, "no hay un composer.json con nombre encima: no se sabe qué paquete lo publica")
	}
	return ""
}

func phpAnalyzer(ctx context.Context, s Search, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error) {
	pkgs := phpPackages(manifests)
	if o.Dist != "" && slices.ContainsFunc(pkgs, func(x phpPackage) bool { return x.name == o.Dist }) {
		return nil, nil
	}
	// Con la misma clase en el mismo espacio de nombres en su árbol, usa la suya.
	top, _, _ := strings.Cut(o.scope, ".")
	if top == "" {
		top = o.Name
	}
	own, err := s.versions(ctx, `SELECT d.path, d.tx FROM symbol_def d
		JOIN path_current c ON c.project_id = d.project_id AND c.path = d.path AND c.tx = d.tx AND c.live
		WHERE d.project_id = $1 AND d.name_lower = lower($2) AND d.name = $2 AND d.lang = $3 LIMIT 5`, p.ID, top, symbols.PHP)
	if err != nil {
		return nil, err
	}
	for _, v := range own {
		data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(v.tx), v.path, symbols.MaxBytes)
		if err != nil {
			continue
		}
		_, masked := maskedSource(v.path, string(data))
		if m := phpNamespaceRE.FindStringSubmatch(masked); m != nil && m[1] == o.Package {
			return nil, nil
		}
	}
	return func(file, src string) (File, bool) { return phpFileUses(o, pkgs, file, src) }, nil
}

// phpLoose son las líneas donde name aparece suelto: no como miembro, variable, parte de una ruta ni declaración.
func phpLoose(masked, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		if inSpans(skip, at) {
			return
		}
		head := masked[max(at-10, 0):at]
		if strings.HasSuffix(head, "$") || strings.HasSuffix(head, `\`) {
			return
		}
		head = strings.TrimRight(head, " \t\n")
		if strings.HasSuffix(head, "->") || strings.HasSuffix(head, "::") || strings.HasSuffix(head, "function") {
			return
		}
		out = append(out, line(at))
	})
	return out
}

// phpMembers son las líneas con `->name` o `::name`.
func phpMembers(masked, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		head := strings.TrimRight(masked[max(at-10, 0):at], " \t\n")
		if !inSpans(skip, at) && (strings.HasSuffix(head, "->") || strings.HasSuffix(head, "::")) {
			out = append(out, line(at))
		}
	})
	return out
}

func phpFileUses(o *Origin, pkgs []phpPackage, file, raw string) (File, bool) {
	if !strings.Contains(raw, o.Name) {
		return File{}, false
	}
	src, masked := maskedSource(file, raw)
	res := newFound(src)
	uses := phpUseStatements(masked)
	var spans [][2]int
	for _, u := range uses {
		spans = append(spans, [2]int{u.from, u.to})
	}
	ns := o.Package
	holder, simple := "", ""
	if o.scope != "" {
		holder = ns + `\` + o.scope
		simple = holder[strings.LastIndexByte(holder, '\\')+1:]
	}
	// Escrito entero: `\Espacio\Nombre` o `\Espacio\Clase::nombre`.
	if holder == "" {
		res.sure = append(res.sure, qualifiedBy(masked, ns, `\`, o.Name, spans)...)
	} else {
		res.sure = append(res.sure, qualifiedBy(masked, holder, "::", o.Name, spans)...)
	}
	full := ns + `\` + o.Name
	seesHolder := false
	at := lineCounter(masked)
	qualified := func(holder, sep string) []int {
		return res.search(sep+" "+holder, func() []int { return qualifiedBy(masked, holder, sep, o.Name, spans) })
	}
	for _, u := range uses {
		line := at(u.from)
		switch {
		case holder == "" && u.spec == full:
			res.imported(line)
			lines := res.search("loose "+u.local(), func() []int { return phpLoose(masked, u.local(), spans) })
			if len(lines) == 0 {
				lines = []int{line}
			}
			res.sure = append(res.sure, lines...)
		case holder != "" && u.spec == holder:
			res.imported(line)
			seesHolder = true
			res.sure = append(res.sure, qualified(u.local(), "::")...)
		case u.spec == ns:
			var lines []int
			if holder == "" {
				lines = qualified(u.local(), `\`)
			} else {
				lines = qualified(u.local()+`\`+simple, "::")
			}
			if len(lines) > 0 {
				res.imported(line)
				res.sure = append(res.sure, lines...)
			}
		}
	}
	if m := phpNamespaceRE.FindStringSubmatch(masked); m != nil && m[1] == ns && len(res.sure) == 0 {
		var lines []int
		if holder == "" {
			lines = phpLoose(masked, o.Name, spans)
		} else {
			lines = qualifiedBy(masked, simple, "::", o.Name, spans)
			seesHolder = true
		}
		if len(lines) > 0 {
			res.doubt("está en el mismo espacio de nombres y lo usa sin `use`")
			res.maybe = append(res.maybe, lines...)
		}
	}
	if holder != "" && seesHolder && len(res.sure) == 0 {
		if lines := phpMembers(masked, o.Name, spans); len(lines) > 0 {
			res.doubt("es un miembro: sin analizar tipos no se sabe sobre qué valor se usa")
			res.maybe = append(res.maybe, lines...)
		}
	}
	declared := ""
	for _, p := range pkgs {
		if o.Dist != "" && ancestor(p.path, file) && slices.Contains(p.requires, o.Dist) {
			declared = p.path
			break
		}
	}
	return res.file(o, declared)
}

func phpExternal(_, masked string, add func(string), members func(string, string)) {
	for _, u := range phpUseStatements(masked) {
		if strings.Contains(u.spec, `\`) {
			add(u.local())
			members(u.local(), "::")
			members(u.local(), `\`)
		}
	}
}

func phpBrought(masked, name string, mark func(string, int, int)) {
	for _, u := range phpUseStatements(masked) {
		last := u.spec[strings.LastIndexByte(u.spec, '\\')+1:]
		if last == name || u.alias == name {
			mark(last, u.from, u.to)
		}
	}
}
