package lockfile

// Manifiestos que declaran dependencias con su versión, para los proyectos sin archivo de bloqueo: build.gradle(.kts),
// catálogos de versiones de Gradle, proyectos de MSBuild (.csproj, Directory.Packages.props), packages.config, Gemfile y
// composer.json. De aquí solo sale lo que dice una versión exacta: un rango no dice qué se usa. No se ejecuta nada (un
// build.gradle o un Gemfile son programas; se leen como texto, línea a línea). Si la carpeta tiene su archivo de bloqueo,
// manda este (ver Shadow).

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/ajeno"
)

const (
	maxDeclLine   = 2000 // bytes de una línea en los que se busca
	maxPerLine    = 20   // dependencias de una línea
	maxReferences = 2000 // referencias que se guardan de un manifiesto
)

// declaredFormat elige el lector de un manifiesto por el nombre del archivo.
func declaredFormat(base string) (format, bool) {
	switch base {
	case "build.gradle", "build.gradle.kts":
		return format{"Maven", parseGradleBuild}, true
	case "Directory.Packages.props", "Directory.Build.props":
		return format{"NuGet", parseMSBuild}, true
	case "packages.config":
		return format{"NuGet", parsePackagesConfig}, true
	case "Gemfile":
		return format{"RubyGems", parseGemfileDecl}, true
	case "composer.json":
		return format{"Packagist", parseComposerJSON}, true
	}
	switch {
	case strings.HasSuffix(base, ".versions.toml"):
		return format{"Maven", parseCatalog}, true
	case strings.HasSuffix(base, ".csproj"), strings.HasSuffix(base, ".fsproj"), strings.HasSuffix(base, ".vbproj"):
		return format{"NuGet", parseMSBuild}, true
	}
	return format{}, false
}

// Declared dice si la ruta es un manifiesto que declara dependencias (no un archivo de bloqueo).
func Declared(path string) bool {
	_, ok := declaredFormat(path[strings.LastIndexByte(path, '/')+1:])
	return ok
}

// Shadow quita los manifiestos cuyo archivo de bloqueo está entre las rutas: el bloqueo dice lo que de verdad se usa, y
// sumar lo declarado daría avisos de versiones que no se usan.
func Shadow(paths []string) []string {
	beside := map[string]bool{} // «carpeta/nombre del bloqueo»
	gradle, nuget := false, false
	for _, p := range paths {
		base := p[strings.LastIndexByte(p, '/')+1:]
		beside[p] = true
		gradle = gradle || strings.HasSuffix(base, "gradle.lockfile")
		nuget = nuget || base == "packages.lock.json" || strings.HasPrefix(base, "packages.") && strings.HasSuffix(base, ".lock.json")
	}
	return slices.DeleteFunc(slices.Clone(paths), func(p string) bool {
		i := strings.LastIndexByte(p, '/') + 1
		dir, base := p[:i], p[i:]
		switch {
		case base == "build.gradle" || base == "build.gradle.kts":
			return beside[dir+"gradle.lockfile"]
		case strings.HasSuffix(base, ".versions.toml"):
			return gradle // el catálogo es de todo el proyecto
		case strings.HasSuffix(base, ".csproj") || strings.HasSuffix(base, ".fsproj") || strings.HasSuffix(base, ".vbproj"):
			return beside[dir+"packages.lock.json"]
		case base == "Directory.Packages.props" || base == "Directory.Build.props":
			return nuget
		case base == "Gemfile":
			return beside[dir+"Gemfile.lock"]
		case base == "composer.json":
			return beside[dir+"composer.lock"]
		}
		return false
	})
}

// codeLines recorre las líneas de un programa (Gradle, Ruby) sin las que son comentario; las muy largas se cortan.
func codeLines(ctx context.Context, data []byte, fn func(string)) error {
	block := false
	return eachLine(ctx, data, func(line string) {
		t := strings.TrimSpace(line[:min(len(line), maxDeclLine)])
		if block {
			_, after, found := strings.Cut(t, "*/")
			if !found {
				return
			}
			t, block = strings.TrimSpace(after), false
		}
		if strings.HasPrefix(t, "/*") {
			_, after, found := strings.Cut(t[2:], "*/")
			if !found {
				block = true
				return
			}
			t = strings.TrimSpace(after)
		}
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") {
			return
		}
		fn(t)
	})
}

var (
	gradleConf = `(?:^|[{;])\s*([A-Za-z]*(?:[Ii]mplementation|[Aa]pi|[Cc]ompile|CompileOnly|compileOnly|RuntimeOnly|runtimeOnly|Processor|classpath|kapt|ksp|compileOnlyApi))\b\s*\(?\s*`
	gradleDep  = regexp.MustCompile(gradleConf + `(?:(?:enforcedPlatform|platform)\s*\(\s*)?["']([^"':\s]+):([^"':\s]+)(?::([^"'@:\s]+))?(?:[@:][\w.-]+)?["']`)
	gradleMap  = regexp.MustCompile(gradleConf + `group\s*[:=]\s*["']([^"']+)["']\s*,\s*name\s*[:=]\s*["']([^"']+)["'](?:\s*,\s*version\s*[:=]\s*["']([^"']+)["'])?`)
	gradleVar  = regexp.MustCompile(`^(?:(?:val|var|def|const val|ext\.|extra\.)\s*)?([A-Za-z_]\w*)\s*(?::\s*String\s*)?=\s*["']([A-Za-z0-9][\w.+-]*)["']$`)
)

// gradleDecl es una dependencia escrita en un build.gradle.
type gradleDecl struct {
	config, group, artifact, version string
}

func gradleDecls(ctx context.Context, data []byte) (deps []gradleDecl, vars map[string]string, truncated bool, err error) {
	vars = map[string]string{}
	err = codeLines(ctx, data, func(line string) {
		if m := gradleVar.FindStringSubmatch(strings.TrimSuffix(line, ";")); m != nil {
			if len(vars) < maxProperties {
				vars[m[1]] = m[2]
			}
			return
		}
		for _, re := range []*regexp.Regexp{gradleDep, gradleMap} {
			for _, m := range re.FindAllStringSubmatch(line, maxPerLine) {
				if len(deps) >= maxReferences {
					truncated = true
					return
				}
				deps = append(deps, gradleDecl{m[1], m[2], m[3], m[4]})
			}
		}
	})
	return deps, vars, truncated, err
}

// gradleVersion resuelve `$x` y `${x}` con las variables del propio archivo; lo que no se sabe o no es exacto queda vacío.
func gradleVersion(v string, vars map[string]string) string {
	if name, ok := strings.CutPrefix(v, "$"); ok {
		v = vars[strings.Trim(name, "{}")]
	}
	if strings.ContainsAny(v, "+$") || strings.HasPrefix(v, "latest.") {
		return ""
	}
	return mavenVersion(v)
}

func parseGradleBuild(ctx context.Context, b *builder, data []byte) error {
	deps, vars, truncated, err := gradleDecls(ctx, data)
	if err != nil {
		return err
	}
	b.truncated = b.truncated || truncated
	for _, d := range deps {
		b.direct(b.add(d.group+":"+d.artifact, gradleVersion(d.version, vars), strings.Contains(strings.ToLower(d.config), "test")))
	}
	return nil
}

// GradleCoordinates son los «grupo:artefacto» que pide un build.gradle o un catálogo, con versión o sin ella.
func GradleCoordinates(ctx context.Context, path string, data []byte) (out []string) {
	defer ajeno.Red("gradle", func(error) { out = nil })
	return gradleCoordinatesHere(ctx, path, data)
}

func gradleCoordinatesHere(ctx context.Context, path string, data []byte) []string {
	if len(data) > MaxBytes {
		return nil
	}
	var out []string
	if strings.HasSuffix(path, ".versions.toml") {
		_, libs, err := catalog(ctx, data)
		if err != nil {
			return nil
		}
		for _, l := range libs {
			out = append(out, l.name)
		}
		return out
	}
	deps, _, _, err := gradleDecls(ctx, data)
	if err != nil {
		return nil
	}
	for _, d := range deps {
		out = append(out, d.group+":"+d.artifact)
	}
	return out
}

// Un catálogo (gradle/libs.versions.toml):
//
//	[versions]
//	guava = "32.1.2-jre"
//	[libraries]
//	guava = { module = "com.google.guava:guava", version.ref = "guava" }
//	otra = "grupo:artefacto:1.0"
var (
	catalogEntry   = regexp.MustCompile(`^["']?([\w.-]+)["']?\s*=\s*(.*)$`)
	catalogString  = regexp.MustCompile(`^["']([^"']*)["']`)
	catalogModule  = regexp.MustCompile(`\bmodule\s*=\s*["']([^"']+)["']`)
	catalogGroup   = regexp.MustCompile(`\bgroup\s*=\s*["']([^"']+)["']`)
	catalogName    = regexp.MustCompile(`\bname\s*=\s*["']([^"']+)["']`)
	catalogRef     = regexp.MustCompile(`\bversion\.ref\s*=\s*["']([^"']+)["']`)
	catalogVersion = regexp.MustCompile(`\bversion\s*=\s*["']([^"']+)["']`)
)

type catalogLib struct{ name, version, ref string }

func catalog(ctx context.Context, data []byte) (versions map[string]string, libs []catalogLib, err error) {
	versions = map[string]string{}
	section := ""
	err = codeLines(ctx, data, func(line string) {
		if line[0] == '[' {
			section = strings.Trim(line, "[] \t")
			return
		}
		m := catalogEntry.FindStringSubmatch(line)
		if m == nil {
			return
		}
		key, value := m[1], m[2]
		first := func(re *regexp.Regexp) string {
			if s := re.FindStringSubmatch(value); s != nil {
				return s[1]
			}
			return ""
		}
		switch section {
		case "versions":
			if len(versions) < maxProperties {
				versions[key] = first(catalogString)
			}
		case "libraries":
			if len(libs) >= maxReferences {
				return
			}
			var lib catalogLib
			if s := first(catalogString); s != "" {
				if parts := strings.Split(s, ":"); len(parts) >= 2 {
					lib.name = parts[0] + ":" + parts[1]
					if len(parts) == 3 {
						lib.version = parts[2]
					}
				}
			} else {
				lib.name = first(catalogModule)
				if g, n := first(catalogGroup), first(catalogName); lib.name == "" && g != "" && n != "" {
					lib.name = g + ":" + n
				}
				lib.ref, lib.version = first(catalogRef), first(catalogVersion)
			}
			if lib.name != "" {
				libs = append(libs, lib)
			}
		}
	})
	return versions, libs, err
}

func parseCatalog(ctx context.Context, b *builder, data []byte) error {
	versions, libs, err := catalog(ctx, data)
	if err != nil {
		return err
	}
	for _, l := range libs {
		v := l.version
		if l.ref != "" {
			v = versions[l.ref]
		}
		b.direct(b.add(l.name, gradleVersion(v, nil), false))
	}
	return nil
}

// walkXML recorre un XML con los topes de parsePOM y sin DOCTYPE (no hay entidades propias ni externas). open ve cada
// elemento al abrirse y close al cerrarse, con su texto ("" si es desmedido).
func walkXML(ctx context.Context, data []byte, open func(stack []string, attrs []xml.Attr), closed func(stack []string, text string)) error {
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.CharsetReader = xmlCharset
	var (
		stack []string
		text  strings.Builder
		long  bool
	)
	for n := 0; ; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("no se admite DOCTYPE") // idioma: no
		case xml.StartElement:
			if len(stack) >= maxXMLDepth || len(t.Name.Local) > maxXMLName {
				return errors.New("XML demasiado anidado o con nombres desmedidos") // idioma: no
			}
			stack = append(stack, t.Name.Local)
			text.Reset()
			long = false
			if open != nil {
				open(stack, t.Attr)
			}
		case xml.CharData:
			if text.Len()+len(t) > maxXMLText {
				long = true
			} else {
				text.Write(t)
			}
		case xml.EndElement:
			value := ""
			if !long {
				value = strings.TrimSpace(text.String())
			}
			if closed != nil {
				closed(stack, value)
			}
			stack = stack[:len(stack)-1]
			text.Reset()
		}
	}
}

func attr(attrs []xml.Attr, name string) string {
	for _, a := range attrs {
		if strings.EqualFold(a.Name.Local, name) && len(a.Value) <= maxXMLText {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// MSProject es lo que se lee de un proyecto de MSBuild.
type MSProject struct {
	PackageID  string // el paquete de NuGet que publica, si lo dice
	Assembly   string // AssemblyName
	Namespace  string // RootNamespace
	References []NuGetRef
	Usings     []MSUsing // los `global using` que añade con <Using Include="…">
}

// MSUsing es un elemento <Using> de un proyecto.
type MSUsing struct {
	Name, Alias string
	Static      bool
}

// NuGetRef es un paquete que se pide; Version está vacía si no la dice el propio archivo.
type NuGetRef struct{ Name, Version string }

// ReadMSBuild lee un .csproj, .fsproj, .vbproj o un Directory.*.props. Las propiedades `$(X)` solo se resuelven con las del
// propio archivo; no se siguen importaciones ni condiciones.
func ReadMSBuild(ctx context.Context, data []byte) (out MSProject, err error) {
	defer ajeno.Red("msbuild", func(e error) { out, err = MSProject{}, e })
	return readMSBuildHere(ctx, data)
}

func readMSBuildHere(ctx context.Context, data []byte) (MSProject, error) {
	var out MSProject
	if len(data) > MaxBytes {
		return out, errTooLarge
	}
	props := map[string]string{}
	cur := -1
	isRef := func(name string) bool { return name == "PackageReference" || name == "PackageVersion" }
	err := walkXML(ctx, data,
		func(stack []string, attrs []xml.Attr) {
			if stack[len(stack)-1] == "Using" {
				if name := attr(attrs, "Include"); name != "" && len(out.Usings) < maxReferences {
					out.Usings = append(out.Usings, MSUsing{name, attr(attrs, "Alias"), strings.EqualFold(attr(attrs, "Static"), "true")})
				}
			}
			if !isRef(stack[len(stack)-1]) {
				return
			}
			cur = -1
			name := attr(attrs, "Include")
			if name == "" {
				name = attr(attrs, "Update")
			}
			if name != "" && len(out.References) < maxReferences {
				out.References = append(out.References, NuGetRef{name, attr(attrs, "Version")})
				cur = len(out.References) - 1
			}
		},
		func(stack []string, text string) {
			leaf := stack[len(stack)-1]
			parent := ""
			if len(stack) > 1 {
				parent = stack[len(stack)-2]
			}
			switch {
			case isRef(leaf):
				cur = -1
			case isRef(parent) && leaf == "Version" && cur >= 0:
				out.References[cur].Version = text
			case parent == "PropertyGroup" && len(props) < maxProperties && len(text) <= maxExpanded:
				props[leaf] = text
			}
		})
	if err != nil {
		return MSProject{}, err
	}
	for i, r := range out.References {
		if name, ok := strings.CutPrefix(r.Version, "$("); ok {
			out.References[i].Version = props[strings.TrimSuffix(name, ")")]
		}
	}
	literal := func(s string) string {
		if strings.Contains(s, "$(") {
			return ""
		}
		return s
	}
	out.PackageID, out.Assembly, out.Namespace = literal(props["PackageId"]), literal(props["AssemblyName"]), literal(props["RootNamespace"])
	return out, nil
}

// nugetVersion acepta una versión literal o la fijada "[1.0]"; los rangos y las flotantes ("1.*") no dicen qué se usa.
func nugetVersion(v string) string {
	if strings.ContainsAny(v, "*$") {
		return ""
	}
	return mavenVersion(v)
}

func parseMSBuild(ctx context.Context, b *builder, data []byte) error {
	p, err := ReadMSBuild(ctx, data)
	if err != nil {
		return err
	}
	for _, r := range p.References {
		b.direct(b.add(r.Name, nugetVersion(r.Version), false))
	}
	return nil
}

func parsePackagesConfig(ctx context.Context, b *builder, data []byte) error {
	return walkXML(ctx, data, func(stack []string, attrs []xml.Attr) {
		if len(stack) == 2 && stack[0] == "packages" && stack[1] == "package" {
			b.direct(b.add(attr(attrs, "id"), attr(attrs, "version"), attr(attrs, "developmentDependency") == "true"))
		}
	}, nil)
}

// gemExact es `gem "nombre", "1.2.3"` (o "= 1.2.3") sin una segunda restricción: la única forma que dice la versión.
var gemExact = regexp.MustCompile(`^gem\s*\(?\s*["']([\w.-]+)["']\s*,\s*["'](?:=\s*)?(\d[\w.]*)["']\s*(?:\)?\s*$|,\s*[a-z_]+:|\)?\s*#)`)

func parseGemfileDecl(ctx context.Context, b *builder, data []byte) error {
	return codeLines(ctx, data, func(line string) {
		if m := gemExact.FindStringSubmatch(line); m != nil {
			b.direct(b.add(m[1], m[2], false))
		}
	})
}

var composerExact = regexp.MustCompile(`^v?(\d+(?:\.\d+){1,3}(?:-[0-9A-Za-z.]+)?)$`)

// composer.json: solo las versiones exactas de require y require-dev.
func parseComposerJSON(_ context.Context, b *builder, data []byte) error {
	var v struct {
		Require map[string]any `json:"require"`
		Dev     map[string]any `json:"require-dev"`
	}
	// «require»: [] es un objeto vacío escrito por composer.
	if err := readJSON(bytes.ReplaceAll(data, []byte("[]"), []byte("{}")), &v); err != nil {
		return err
	}
	for i, list := range []map[string]any{v.Require, v.Dev} {
		for name, raw := range list {
			s, ok := raw.(string)
			if !ok || !strings.Contains(name, "/") {
				continue
			}
			if m := composerExact.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
				b.direct(b.add(strings.ToLower(name), m[1], i == 1))
			}
		}
	}
	return nil
}

// POM es lo que se lee de un pom.xml para saber qué publica y qué pide.
type POM struct {
	Group, Artifact string
	Dependencies    []string // «grupo:artefacto», con versión o sin ella
}

// ReadPOM lee un pom.xml: solo lo que dice el propio archivo (`${project.groupId}` se resuelve; el resto de propiedades, no).
func ReadPOM(ctx context.Context, data []byte) (out POM, err error) {
	defer ajeno.Red("pom", func(e error) { out, err = POM{}, e })
	return readPOMHere(ctx, data)
}

func readPOMHere(ctx context.Context, data []byte) (POM, error) {
	var out POM
	if len(data) > MaxBytes {
		return out, errTooLarge
	}
	var cur mavenDep
	parentGroup := ""
	var deps []mavenDep
	err := walkXML(ctx, data, nil, func(stack []string, text string) {
		path := strings.Join(stack[:min(len(stack), 5)], "/")
		switch {
		case len(stack) == 2 && path == "project/groupId":
			out.Group = text
		case len(stack) == 2 && path == "project/artifactId":
			out.Artifact = text
		case len(stack) == 3 && path == "project/parent/groupId":
			parentGroup = text
		case len(stack) == 3 && path == "project/dependencies/dependency":
			if len(deps) < maxReferences {
				deps = append(deps, cur)
			}
			cur = mavenDep{}
		case len(stack) == 4 && strings.HasPrefix(path, "project/dependencies/dependency/"):
			cur.set(stack[3], text)
		}
	})
	if err != nil {
		return POM{}, err
	}
	if out.Group == "" {
		out.Group = parentGroup
	}
	for _, d := range deps {
		if d.group == "${project.groupId}" || d.group == "${pom.groupId}" {
			d.group = out.Group
		}
		if d.group != "" && d.artifact != "" {
			out.Dependencies = append(out.Dependencies, d.group+":"+d.artifact)
		}
	}
	return out, nil
}
