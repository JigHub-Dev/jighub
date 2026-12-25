package usos

// C#. `using Espacio;` trae un espacio de nombres entero, así que un nombre suelto solo es seguro si ese es el único espacio
// ajeno que el archivo importa; con un alias, `using static` o el nombre completo lo es siempre. La dependencia es el
// PackageReference del .csproj con el PackageId (o el nombre) del proyecto que lo publica. Los `global using` valen para todo
// lo que cuelga de su proyecto: los del .csproj y los de GlobalUsings.cs o Usings.cs.

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/deps/lockfile"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

const famDotnet = "dotnet"

var dotnetFamily = family{
	langs:     []string{symbols.CSharp},
	manifests: []string{"directory.build.props", "packages.config", "usings.cs"},
	like:      []string{"%.csproj", "%.fsproj", "%.vbproj", "%globalusings.cs"},
	mayImport: []string{"using", "."},
	origin:    dotnetOrigin,
	analyzer:  dotnetAnalyzer,
	external:  dotnetExternal,
	brought:   dotnetBrought,
	public:    func(_, _, _ string) bool { return true },
}

var (
	csUsingRE      = regexp.MustCompile(`(?m)^[ \t]*(?:global[ \t]+)?using[ \t]+(static[ \t]+)?(?:([A-Za-z_]\w*)[ \t]*=[ \t]*)?(?:global::)?([A-Za-z_][\w.]*)(?:<[^;\n]*>)?[ \t]*;`)
	csNamespaceRE  = regexp.MustCompile(`(?m)^[ \t]*namespace[ \t]+([A-Za-z_][\w.]*)`)
	csNewRE        = regexp.MustCompile(`\bnew[ \t]+([A-Z]\w*)`)
	csQualifiedRE  = regexp.MustCompile(`\b([A-Z]\w*)\.([A-Z]\w*)`)
	csFrameworkTop = words(`System Microsoft Windows`)
)

type csUsing struct {
	spec, alias string
	static      bool
	from, to    int // -1 en un `global using` de otro sitio
}

func (u csUsing) framework() bool {
	first, _, _ := strings.Cut(u.spec, ".")
	return csFrameworkTop[first]
}

func csUsings(masked string) []csUsing {
	var out []csUsing
	for _, m := range csUsingRE.FindAllStringSubmatchIndex(masked, maxImportsRead) {
		u := csUsing{spec: masked[m[6]:m[7]], static: m[2] >= 0, from: m[0], to: m[1]}
		if m[4] >= 0 {
			u.alias = masked[m[4]:m[5]]
		}
		out = append(out, u)
	}
	return out
}

// csNamespace separa el ámbito de una definición en su espacio de nombres y los tipos que la contienen.
func csNamespace(masked, scope string) (ns, types string) {
	for _, m := range csNamespaceRE.FindAllStringSubmatch(masked, 50) {
		n := m[1]
		if scope == n || strings.HasPrefix(scope, n+".") {
			if len(n) > len(ns) {
				ns = n
			}
		}
	}
	if ns != "" {
		return ns, strings.TrimPrefix(strings.TrimPrefix(scope, ns), ".")
	}
	// `namespace X;` no abre ámbito: el espacio es el del archivo.
	if m := csNamespaceRE.FindStringSubmatch(masked); m != nil {
		return m[1], scope
	}
	return "", scope
}

// csProject es el nombre con el que se publica o se reconoce un proyecto de MSBuild.
func csProject(ctx context.Context, m manifest) (name string, refs []string) {
	p, err := lockfile.ReadMSBuild(ctx, []byte(m.Src))
	if err != nil {
		return "", nil
	}
	for _, r := range p.References {
		refs = append(refs, strings.ToLower(r.Name))
	}
	if !strings.HasSuffix(strings.ToLower(m.Path), "proj") {
		return "", refs
	}
	base := path.Base(m.Path)
	for _, n := range []string{p.PackageID, p.Assembly, strings.TrimSuffix(base, path.Ext(base))} {
		if n != "" {
			return strings.ToLower(n), refs
		}
	}
	return "", refs
}

func dotnetOrigin(o *Origin, manifests []manifest, defSrc string) string {
	_, masked := maskedSource(o.Path, defSrc)
	ns, types := csNamespace(masked, o.scope)
	words := sigWords(o.sig)
	public := slices.Contains(words, "public")
	switch {
	case slices.Contains(words, "private") && !slices.Contains(words, "protected"):
		return "Es privado: nada fuera de su tipo puede usarlo."
	case slices.Contains(words, "internal") && !slices.Contains(words, "protected"):
		return "Es `internal`: solo se ve dentro de su ensamblado."
	case !public && types == "" && jvmType(o.Kind):
		return "No es `public`: sin decirlo, un tipo de C# es `internal`."
	case ns == "":
		return "No está en un espacio de nombres: no se sabe cómo lo importaría otro proyecto."
	case !public:
		o.Doubt = append(o.Doubt, "no consta que sea `public`")
	}
	o.scope, o.Package, o.Member = types, ns, types != ""
	o.word = ns[strings.LastIndexByte(ns, '.')+1:]
	full := ns + "." + o.Name
	if types != "" {
		full = ns + "." + types + "." + o.Name
	}
	o.Exact = []string{full}
	named := slices.DeleteFunc(slices.Clone(manifests), func(m manifest) bool {
		return !strings.HasSuffix(strings.ToLower(m.Path), "proj") || !ancestor(m.Path, o.Path)
	})
	if m, ok := nearest(o.Path, named, func(m manifest) string { return m.Path }); ok {
		o.Dist, _ = csProject(context.Background(), m)
	}
	if o.Dist == "" {
		o.Doubt = append(o.Doubt, "no hay un .csproj encima que diga con qué nombre se publica")
	}
	return ""
}

// csDecl es un manifiesto del consumidor: lo que pide, con qué nombre se publica y lo que importa para todos sus archivos.
type csDecl struct {
	path, own string
	refs      []string
	globals   []csUsing
}

var csGlobalRE = regexp.MustCompile(`(?m)^[ \t]*global[ \t]+using[ \t]`)

// csGlobals son los `global using` que valen para file, sin los que ya escribe él (own).
func csGlobals(decls []csDecl, file string, own []csUsing) []csUsing {
	seen := map[string]bool{}
	for _, u := range own {
		seen[u.alias+"="+u.spec] = true
	}
	var out []csUsing
	for _, d := range decls {
		if !ancestor(d.path, file) || d.path == file {
			continue
		}
		for _, u := range d.globals {
			if k := u.alias + "=" + u.spec; !seen[k] && len(out) < maxImportsRead {
				seen[k] = true
				out = append(out, u)
			}
		}
	}
	return out
}

func csDecls(ctx context.Context, manifests []manifest) []csDecl {
	var out []csDecl
	for _, m := range manifests {
		if path.Base(m.Path) == "packages.config" {
			f, err := lockfile.Parse(ctx, m.Path, []byte(m.Src))
			if err != nil {
				continue
			}
			d := csDecl{path: m.Path}
			for _, p := range f.Packages {
				d.refs = append(d.refs, strings.ToLower(p.Name))
			}
			out = append(out, d)
			continue
		}
		if strings.HasSuffix(strings.ToLower(m.Path), ".cs") {
			_, masked := maskedSource(m.Path, m.Src)
			d := csDecl{path: m.Path}
			for _, u := range csUsings(masked) {
				if csGlobalRE.MatchString(masked[u.from:u.to]) {
					u.from, u.to = -1, -1
					d.globals = append(d.globals, u)
				}
			}
			out = append(out, d)
			continue
		}
		own, refs := csProject(ctx, m)
		d := csDecl{path: m.Path, own: own, refs: refs}
		if p, err := lockfile.ReadMSBuild(ctx, []byte(m.Src)); err == nil {
			for _, u := range p.Usings {
				d.globals = append(d.globals, csUsing{spec: u.Name, alias: u.Alias, static: u.Static, from: -1, to: -1})
			}
		}
		out = append(out, d)
	}
	return out
}

func csDeclared(decls []csDecl, file, dist string) string {
	for _, d := range decls {
		if dist != "" && ancestor(d.path, file) && slices.Contains(d.refs, dist) {
			return d.path
		}
	}
	return ""
}

func dotnetAnalyzer(ctx context.Context, s Search, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error) {
	decls := csDecls(ctx, manifests)
	if o.Dist != "" && slices.ContainsFunc(decls, func(d csDecl) bool { return d.own == o.Dist }) {
		return nil, nil // publica lo mismo: lo que usa es lo suyo
	}
	// Con un tipo propio de ese nombre, el nombre suelto puede ser el suyo.
	top, _, _ := strings.Cut(o.scope, ".")
	if top == "" {
		top = o.Name
	}
	own, err := s.versions(ctx, `SELECT d.path, d.tx FROM symbol_def d
		JOIN path_current c ON c.project_id = d.project_id AND c.path = d.path AND c.tx = d.tx AND c.live
		WHERE d.project_id = $1 AND d.name_lower = lower($2) AND d.name = $2 AND d.lang = $3 AND d.kind = ANY($4::text[]) LIMIT 1`,
		p.ID, top, symbols.CSharp, []string{symbols.KindClass, symbols.KindInterface, symbols.KindStruct, symbols.KindEnum})
	if err != nil {
		return nil, err
	}
	return func(file, src string) (File, bool) {
		f, ok := dotnetUses(o, decls, file, src)
		if ok && len(own) > 0 {
			f.Certainty, f.Why = Maybe, append(f.Why, "este proyecto define su propio «"+top+"»")
		}
		return f, ok
	}, nil
}

func dotnetUses(o *Origin, decls []csDecl, file, raw string) (File, bool) {
	if !strings.Contains(raw, o.Name) {
		return File{}, false
	}
	src, masked := maskedSource(file, raw)
	res := newFound(src)
	usings := csUsings(masked)
	var spans [][2]int
	for _, u := range usings {
		spans = append(spans, [2]int{u.from, u.to})
	}
	for _, m := range csNamespaceRE.FindAllStringIndex(masked, 50) {
		spans = append(spans, [2]int{m[0], m[1]})
	}
	ns, full := o.Package, o.Exact[0]
	holder, simple := "", ""
	if o.scope != "" {
		holder = ns + "." + o.scope
		simple = holder[strings.LastIndexByte(holder, '.')+1:]
	}
	member := o.scope != "" && !jvmType(o.Kind)
	res.sure = append(res.sure, qualifiedBy(masked, full[:strings.LastIndexByte(full, '.')], ".", o.Name, spans)...)

	// via: la línea del `using` de su espacio; -1 si lo trae un `global using`.
	others, via, seesHolder := 0, 0, false
	imported := func(line int) {
		if line > 0 {
			res.imported(line)
		}
	}
	at := lineCounter(masked)
	bySimple := func(name string) []int {
		return res.search("loose "+name, func() []int { return loose(masked, name, spans) })
	}
	byHolder := func(holder string) []int {
		return res.search("in "+holder, func() []int { return qualifiedBy(masked, holder, ".", o.Name, spans) })
	}
	for _, u := range append(csGlobals(decls, file, usings), usings...) {
		line := -1
		if u.from >= 0 {
			line = at(u.from)
		}
		switch {
		case u.alias != "" && u.spec == full:
			imported(line)
			res.sure = append(res.sure, bySimple(u.alias)...)
		case u.alias != "" && holder != "" && u.spec == holder:
			imported(line)
			seesHolder = true
			res.sure = append(res.sure, byHolder(u.alias)...)
		case u.static && holder != "" && u.spec == holder:
			imported(line)
			seesHolder = true
			res.sure = append(res.sure, bySimple(o.Name)...)
		case u.alias == "" && !u.static && u.spec == ns:
			via = line
		case !u.framework() && u.alias == "" && !u.static:
			others++
		}
	}
	// El nombre visible sin calificar: el tipo, o `Tipo.miembro`.
	visible := func() []int {
		if holder == "" {
			return loose(masked, o.Name, spans)
		}
		return qualifiedBy(masked, simple, ".", o.Name, spans)
	}
	switch {
	case via != 0:
		lines := visible()
		seesHolder = true
		if len(lines) == 0 {
			break
		}
		imported(via)
		if others == 0 {
			res.sure = append(res.sure, lines...)
		} else {
			res.doubt("importa también otros espacios de nombres: el nombre puede ser de otro")
			res.maybe = append(res.maybe, lines...)
		}
	default:
		inside := slices.ContainsFunc(csNamespaceRE.FindAllStringSubmatch(masked, 50), func(m []string) bool {
			return m[1] == ns || strings.HasPrefix(m[1], ns+".")
		})
		if lines := visible(); inside && len(lines) > 0 && len(res.sure) == 0 {
			seesHolder = true
			res.doubt("está dentro de su espacio de nombres y lo usa sin `using`")
			res.maybe = append(res.maybe, lines...)
		}
	}
	if member && seesHolder && len(res.sure) == 0 {
		if lines := members(masked, o.Name, spans); len(lines) > 0 {
			res.doubt("es un miembro: sin analizar tipos no se sabe sobre qué valor se usa")
			res.maybe = append(res.maybe, lines...)
		}
	}
	return res.file(o, csDeclared(decls, file, o.Dist))
}

// dotnetExternal: un `using` ajeno trae un espacio entero, así que se ofrecen los tipos que el archivo construye o califica.
func dotnetExternal(_, masked string, add func(string), _ func(string, string)) {
	usings, foreign := csUsings(masked), false
	for _, u := range usings {
		if u.framework() {
			continue
		}
		foreign = true
		if u.alias != "" {
			add(u.alias)
		}
	}
	if !foreign && len(usings) > 0 { // sin ningún `using`, puede traerlos un `global using`
		return
	}
	for _, m := range csNewRE.FindAllStringSubmatch(masked, maxHits) {
		add(m[1])
	}
	for _, m := range csQualifiedRE.FindAllStringSubmatch(masked, maxHits) {
		add(m[1])
		if r, _ := utf8.DecodeRuneInString(m[2]); unicode.IsUpper(r) {
			add(m[2])
		}
	}
}

func dotnetBrought(masked, name string, mark func(string, int, int)) {
	for _, u := range csUsings(masked) {
		if u.alias == name {
			mark(u.spec[strings.LastIndexByte(u.spec, '.')+1:], u.from, u.to)
		}
	}
}
