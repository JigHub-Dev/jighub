package usos

// Java y Kotlin. Un nombre se publica como `paquete.Tipo` (o `paquete.función` en Kotlin) y quien lo usa lo importa con ese
// nombre completo, con `*`, lo escribe entero o está en el mismo paquete. La dependencia se busca por sus coordenadas
// («grupo:artefacto») en pom.xml, build.gradle(.kts) o el catálogo de versiones.

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/deps/lockfile"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

const famJVM = "jvm"

// maxImportsRead acota las importaciones que se leen de un archivo.
const maxImportsRead = 500

var jvmFamily = family{
	langs:     []string{symbols.Java, symbols.Kotlin},
	manifests: []string{"pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "libs.versions.toml", "gradle.properties"},
	mayImport: []string{"import", "package"},
	origin:    jvmOrigin,
	analyzer:  jvmAnalyzer,
	external:  jvmExternal,
	brought:   jvmBrought,
	public:    func(file, _, _ string) bool { return !jvmTest(file) },
}

var (
	jvmPackageRE  = regexp.MustCompile(`(?m)^[ \t]*package[ \t]+([\w.]+)`)
	jvmImportRE   = regexp.MustCompile(`(?m)^[ \t]*import[ \t]+(static[ \t]+)?(\w+(?:\.\w+)*(?:\.\*)?)(?:[ \t]+as[ \t]+(\w+))?`)
	jvmGroupRE    = regexp.MustCompile(`(?m)^\s*group\s*=?\s*["']?([A-Za-z][\w.-]*)["']?\s*$`)
	gradleRootRE  = regexp.MustCompile(`(?m)^\s*rootProject\.name\s*=\s*["']([\w.-]+)["']`)
	jvmStdImports = words(`java javax jdk sun kotlin android androidx dalvik`)
)

type jvmImport struct {
	spec, alias string
	static      bool
	from, to    int
}

func (i jvmImport) local() string {
	if i.alias != "" {
		return i.alias
	}
	return i.spec[strings.LastIndexByte(i.spec, '.')+1:]
}

func jvmImports(masked string) []jvmImport {
	var out []jvmImport
	for _, m := range jvmImportRE.FindAllStringSubmatchIndex(masked, maxImportsRead) {
		im := jvmImport{spec: masked[m[4]:m[5]], static: m[2] >= 0, from: m[0], to: m[1]}
		if m[6] >= 0 {
			im.alias = masked[m[6]:m[7]]
		}
		out = append(out, im)
	}
	return out
}

func jvmTest(file string) bool {
	p := "/" + file
	return strings.Contains(p, "/src/test/") || strings.Contains(p, "/src/androidTest/")
}

// jvmType dice si la definición es un tipo (y no un método, constante o variable).
func jvmType(kind string) bool {
	switch kind {
	case symbols.KindClass, symbols.KindInterface, symbols.KindEnum, symbols.KindStruct, symbols.KindType:
		return true
	}
	return false
}

// jvmCoordinates son las coordenadas con las que se publica lo que hay en file ("" si no se sabe).
func jvmCoordinates(file string, manifests []manifest) string {
	var above []manifest
	for _, m := range manifests {
		if ancestor(m.Path, file) {
			above = append(above, m)
		}
	}
	// El más cercano primero.
	slices.SortStableFunc(above, func(a, b manifest) int { return len(path.Dir(b.Path)) - len(path.Dir(a.Path)) })
	for _, m := range above {
		if path.Base(m.Path) == "pom.xml" {
			if p, err := lockfile.ReadPOM(context.Background(), []byte(m.Src)); err == nil && p.Group != "" && p.Artifact != "" {
				return p.Group + ":" + p.Artifact
			}
		}
	}
	for _, m := range above {
		if base := path.Base(m.Path); base != "build.gradle" && base != "build.gradle.kts" {
			continue
		}
		dir := path.Dir(m.Path)
		group, artifact := "", ""
		for _, g := range above { // el grupo puede estar en el del proyecto de encima
			if found := jvmGroupRE.FindStringSubmatch(g.Src); found != nil && group == "" {
				group = found[1]
			}
		}
		for _, s := range manifests {
			if path.Dir(s.Path) == dir && strings.HasPrefix(path.Base(s.Path), "settings.gradle") {
				if found := gradleRootRE.FindStringSubmatch(s.Src); found != nil {
					artifact = found[1]
				}
			}
		}
		if artifact == "" && dir != "." {
			artifact = path.Base(dir)
		}
		if group != "" && artifact != "" {
			return group + ":" + artifact
		}
		break
	}
	return ""
}

func jvmOrigin(o *Origin, manifests []manifest, defSrc string) string {
	if jvmTest(o.Path) {
		return "Está en las pruebas (src/test): no se publica."
	}
	words := sigWords(o.sig)
	kotlin := symbols.LangOf(o.Path) == symbols.Kotlin
	switch {
	case slices.Contains(words, "private"):
		return "Es privado: nada fuera de su archivo puede usarlo."
	case kotlin && slices.Contains(words, "internal"):
		return "Es `internal`: solo se ve dentro de su módulo."
	}
	_, masked := maskedSource(o.Path, defSrc)
	m := jvmPackageRE.FindStringSubmatch(masked)
	if m == nil {
		return "Está en el paquete por omisión: desde otro proyecto no se puede importar."
	}
	o.Package = m[1]
	o.word = o.Package[strings.LastIndexByte(o.Package, '.')+1:]
	full := o.Package + "." + o.Name
	if o.scope != "" {
		full = o.Package + "." + o.scope + "." + o.Name
	}
	o.Exact = []string{full}
	o.Dist = jvmCoordinates(o.Path, manifests)
	if !kotlin && o.scope == "" && jvmType(o.Kind) && !slices.Contains(words, "public") {
		o.Doubt = append(o.Doubt, "no está declarado `public`: solo lo ve su paquete")
	}
	if o.Dist == "" {
		o.Doubt = append(o.Doubt, "no se sabe con qué coordenadas (grupo:artefacto) se publica")
	}
	return ""
}

// jvmDecl es un manifiesto del consumidor y lo que pide y publica.
type jvmDecl struct {
	path, own string
	deps      []string
}

func jvmDecls(ctx context.Context, manifests []manifest) []jvmDecl {
	var out []jvmDecl
	for _, m := range manifests {
		switch base := path.Base(m.Path); {
		case base == "pom.xml":
			if p, err := lockfile.ReadPOM(ctx, []byte(m.Src)); err == nil {
				out = append(out, jvmDecl{m.Path, p.Group + ":" + p.Artifact, p.Dependencies})
			}
		case base == "build.gradle" || base == "build.gradle.kts" || base == "libs.versions.toml":
			out = append(out, jvmDecl{path: m.Path, deps: lockfile.GradleCoordinates(ctx, m.Path, []byte(m.Src))})
		}
	}
	return out
}

// jvmDeclared es el manifiesto que pide dist para file: uno de encima o el catálogo del proyecto.
func jvmDeclared(decls []jvmDecl, file, dist string) string {
	if dist == "" {
		return ""
	}
	for _, d := range decls {
		if (ancestor(d.path, file) || path.Base(d.path) == "libs.versions.toml") && slices.Contains(d.deps, dist) {
			return d.path
		}
	}
	return ""
}

func jvmAnalyzer(ctx context.Context, s Search, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error) {
	decls := jvmDecls(ctx, manifests)
	if o.Dist != "" && slices.ContainsFunc(decls, func(d jvmDecl) bool { return d.own == o.Dist }) {
		return nil, nil // publica lo mismo: lo que usa es lo suyo
	}
	// Y el que tiene ese mismo tipo en su árbol (una copia) importa el suyo.
	top := o.scope
	if top == "" && jvmType(o.Kind) {
		top = o.Name
	}
	top, _, _ = strings.Cut(top, ".")
	if top != "" {
		own, err := s.versions(ctx, `SELECT path, tx FROM path_current
			WHERE project_id = $1 AND live AND name_lower = ANY($2::text[]) AND strpos('/' || path, $3) > 0 LIMIT 1`,
			p.ID, []string{strings.ToLower(top) + ".java", strings.ToLower(top) + ".kt"}, "/"+strings.ReplaceAll(o.Package, ".", "/")+"/"+top+".")
		if err != nil || len(own) > 0 {
			return nil, err
		}
	}
	return func(file, src string) (File, bool) { return jvmUses(o, decls, file, src) }, nil
}

func jvmUses(o *Origin, decls []jvmDecl, file, raw string) (File, bool) {
	if !strings.Contains(raw, o.Name) {
		return File{}, false
	}
	src, masked := maskedSource(file, raw)
	res := newFound(src)
	imports := jvmImports(masked)
	var spans [][2]int
	for _, im := range imports {
		spans = append(spans, [2]int{im.from, im.to})
	}
	if m := jvmPackageRE.FindStringIndex(masked); m != nil {
		spans = append(spans, [2]int{m[0], m[1]})
	}
	full := o.Exact[0]
	// holder es el tipo que lo contiene (`paquete.Fuera` o `paquete.Fuera.Dentro`); "" si es de primer nivel.
	holder, simple := "", ""
	if o.scope != "" {
		holder = o.Package + "." + o.scope
		simple = holder[strings.LastIndexByte(holder, '.')+1:]
	}
	member := o.scope != "" && !jvmType(o.Kind)
	// `paquete.Nombre` escrito entero, fuera de las importaciones.
	dot := strings.LastIndexByte(full, '.')
	res.sure = append(res.sure, qualifiedBy(masked, full[:dot], ".", o.Name, spans)...)

	seesHolder := false // el tipo que lo contiene se ve en este archivo
	at := lineCounter(masked)
	bySimple := func(name string) []int {
		return res.search("loose "+name, func() []int { return loose(masked, name, spans) })
	}
	byHolder := func(holder string) []int {
		return res.search("in "+holder, func() []int { return qualifiedBy(masked, holder, ".", o.Name, spans) })
	}
	for _, im := range imports {
		line := at(im.from)
		switch {
		case im.spec == full:
			res.imported(line)
			res.sure = append(res.sure, bySimple(im.local())...)
			if im.alias == "" && len(res.sure) == 0 {
				res.sure = append(res.sure, line)
			}
		case holder != "" && im.spec == holder:
			res.imported(line)
			seesHolder = true
			res.sure = append(res.sure, byHolder(im.local())...)
		case holder != "" && im.spec == holder+".*", holder == "" && im.spec == o.Package+".*":
			if lines := bySimple(o.Name); len(lines) > 0 {
				res.imported(line)
				res.doubt("lo importa con `*`: el nombre puede ser de otro paquete")
				res.maybe = append(res.maybe, lines...)
			}
			seesHolder = seesHolder || holder != ""
		case holder != "" && im.spec == o.Package+".*":
			if lines := byHolder(simple); len(lines) > 0 {
				res.imported(line)
				res.doubt("lo importa con `*`: el tipo puede ser de otro paquete")
				res.maybe = append(res.maybe, lines...)
				seesHolder = true
			}
		}
	}
	if pkg := jvmPackageRE.FindStringSubmatch(masked); pkg != nil && pkg[1] == o.Package && len(res.sure) == 0 {
		var lines []int
		if holder == "" {
			lines = loose(masked, o.Name, spans)
		} else {
			lines = qualifiedBy(masked, simple, ".", o.Name, spans)
			seesHolder = true
		}
		if len(lines) > 0 {
			res.doubt("está en el mismo paquete y lo usa sin importarlo")
			res.maybe = append(res.maybe, lines...)
		}
	}
	// Un método llamado sobre un valor: sin tipos no se sabe de quién es.
	if member && seesHolder && len(res.sure) == 0 {
		if lines := members(masked, o.Name, spans); len(lines) > 0 {
			res.doubt("es un miembro: sin analizar tipos no se sabe sobre qué valor se usa")
			res.maybe = append(res.maybe, lines...)
		}
	}
	return res.file(o, jvmDeclared(decls, file, o.Dist))
}

func jvmExternal(_, masked string, add func(string), members func(string, string)) {
	for _, im := range jvmImports(masked) {
		first, _, _ := strings.Cut(im.spec, ".")
		if jvmStdImports[first] || strings.HasSuffix(im.spec, "*") {
			continue
		}
		add(im.local())
		members(im.local(), ".")
	}
}

func jvmBrought(masked, name string, mark func(string, int, int)) {
	for _, im := range jvmImports(masked) {
		last := im.spec[strings.LastIndexByte(im.spec, '.')+1:]
		if last == name || im.alias == name {
			mark(last, im.from, im.to)
		}
	}
}
