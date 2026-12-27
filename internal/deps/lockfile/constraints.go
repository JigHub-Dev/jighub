package lockfile

// Lo que un manifiesto pide, tal como está escrito: «^1.2», «>=2,<3», «~> 7.0». No se resuelve nada: la versión que de verdad
// se usa la dice el archivo de bloqueo. Sirve para enseñar dónde se declara cada paquete.

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/ajeno"
)

// Constraint es una dependencia escrita en un manifiesto.
type Constraint struct {
	Ecosystem string
	Name      string // canónico, como en Package
	Spec      string // lo escrito; vacío si el manifiesto no dice versión
	Dev       bool
}

const (
	maxConstraints = 5000
	maxSpec        = 200
)

// Manifests son los nombres exactos, en minúsculas, de los manifiestos que Constraints lee; ManifestPatterns, los que se
// reconocen por el final o el principio (para LIKE).
var (
	Manifests = []string{"package.json", "go.mod", "cargo.toml", "pyproject.toml", "composer.json", "gemfile", "pom.xml",
		"build.gradle", "build.gradle.kts", "directory.packages.props", "directory.build.props", "packages.config"}
	ManifestPatterns = []string{"requirements%.txt", "%.versions.toml", "%.csproj", "%.fsproj", "%.vbproj"}
)

// PorPatron acompaña a todo `name_lower LIKE ANY(…)` de manifiestos sobre path_current: es, letra por letra, la condición del
// índice path_current_manifiestos, y sin ella la seguridad por filas obliga a recorrer todos los archivos del proyecto. Un
// patrón nuevo que no quepa aquí no encontraría nada: pide otro índice y otra condición (las pruebas lo comprueban).
const PorPatron = `name_lower ~ '\.(csproj|fsproj|vbproj|gemspec|versions\.toml)$|globalusings\.cs$|^requirements.*\.txt$'`

type constraintList struct {
	eco  string
	list []Constraint
	seen map[Constraint]bool
}

// Las credenciales de una dirección: un manifiesto las escribe para un repositorio privado y lo que pide se enseña tal cual.
var (
	urlUser  = regexp.MustCompile(`://[^/\s"'?#]+@`)
	urlToken = regexp.MustCompile(`(?i)([?&][a-z_]*(?:token|key|secret|password|auth)=)[^&#\s"']+`)
)

// sinCredenciales tapa el usuario y la clave de una dirección (salvo el «git@» de siempre) y los parámetros que la llevan.
func sinCredenciales(spec string) string {
	spec = urlUser.ReplaceAllStringFunc(spec, func(m string) string {
		if m == "://git@" {
			return m
		}
		return "://••••••@"
	})
	return urlToken.ReplaceAllString(spec, "${1}••••••")
}

// add apunta name con su restricción; lo que no parece un nombre no entra.
func (c *constraintList) add(name, spec string, dev bool) {
	spec = sinCredenciales(strings.TrimSpace(spec)) // antes de cortar: no queda media clave
	if !validToken(name, maxName) || len(c.list) >= maxConstraints || !utf8.ValidString(spec) || strings.IndexFunc(spec, unicode.IsControl) >= 0 {
		return
	}
	if len(spec) > maxSpec {
		spec = strings.ToValidUTF8(spec[:maxSpec], "") + "…"
	}
	k := Constraint{Ecosystem: c.eco, Name: name, Spec: spec, Dev: dev}
	if !c.seen[k] {
		c.seen[k] = true
		c.list = append(c.list, k)
	}
}

// Constraints lee lo que pide el manifiesto de esa ruta, ordenado por nombre. Una ruta que no es un manifiesto es un error.
func Constraints(ctx context.Context, path string, data []byte) (out []Constraint, err error) {
	base := path[strings.LastIndexByte(path, '/')+1:]
	if len(data) > MaxBytes {
		return nil, errTooLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer ajeno.Red("manifiesto", func(e error) { out, err = nil, fmt.Errorf("lockfile: %s: %w", base, e) })
	c := &constraintList{seen: map[Constraint]bool{}}
	if err := readConstraints(ctx, c, base, bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))); err != nil {
		return nil, fmt.Errorf("lockfile: %s: %w", base, err)
	}
	slices.SortStableFunc(c.list, func(a, b Constraint) int { return strings.Compare(a.Name, b.Name) })
	return c.list, ctx.Err()
}

func readConstraints(ctx context.Context, c *constraintList, base string, data []byte) error {
	lower := strings.ToLower(base)
	switch {
	case lower == "package.json":
		c.eco = "npm"
		return packageJSONConstraints(c, data)
	case lower == "composer.json":
		c.eco = "Packagist"
		return composerConstraints(c, data)
	case lower == "go.mod":
		c.eco = "Go"
		return goModConstraints(ctx, c, data)
	case lower == "cargo.toml":
		c.eco = "crates.io"
		return cargoConstraints(ctx, c, data)
	case lower == "pyproject.toml":
		c.eco = "PyPI"
		return pyprojectConstraints(ctx, c, data)
	case strings.HasPrefix(lower, "requirements") && strings.HasSuffix(lower, ".txt"):
		c.eco = "PyPI"
		stem := strings.TrimSuffix(strings.TrimPrefix(lower, "requirements"), ".txt")
		dev := strings.Contains(stem, "dev") || strings.Contains(stem, "test")
		return eachLine(ctx, data, func(line string) { c.requirement(line, dev) })
	case lower == "gemfile":
		c.eco = "RubyGems"
		return codeLines(ctx, data, func(line string) {
			if m := gemLine.FindStringSubmatch(line); m != nil {
				var specs []string
				for _, s := range gemSpec.FindAllStringSubmatch(m[2], maxPerLine) {
					specs = append(specs, s[1])
				}
				c.add(m[1], strings.Join(specs, ", "), false)
			}
		})
	case lower == "pom.xml":
		c.eco = "Maven"
		return pomConstraints(ctx, c, data)
	case lower == "build.gradle" || lower == "build.gradle.kts":
		c.eco = "Maven"
		list, _, _, err := gradleDecls(ctx, data)
		for _, d := range list {
			c.add(d.group+":"+d.artifact, d.version, strings.Contains(strings.ToLower(d.config), "test"))
		}
		return err
	case strings.HasSuffix(lower, ".versions.toml"):
		c.eco = "Maven"
		versions, libs, err := catalog(ctx, data)
		for _, l := range libs {
			v := l.version
			if l.ref != "" {
				v = versions[l.ref]
			}
			c.add(l.name, v, false)
		}
		return err
	case lower == "packages.config":
		c.eco = "NuGet"
		return walkXML(ctx, data, func(stack []string, attrs []xml.Attr) {
			if len(stack) == 2 && stack[0] == "packages" && stack[1] == "package" {
				c.add(attr(attrs, "id"), attr(attrs, "version"), attr(attrs, "developmentDependency") == "true")
			}
		}, nil)
	case strings.HasSuffix(lower, ".csproj"), strings.HasSuffix(lower, ".fsproj"), strings.HasSuffix(lower, ".vbproj"),
		lower == "directory.packages.props", lower == "directory.build.props":
		c.eco = "NuGet"
		p, err := ReadMSBuild(ctx, data)
		for _, r := range p.References {
			c.add(r.Name, r.Version, false)
		}
		return err
	}
	return errUnknown
}

// localSpec dice si la restricción apunta a una carpeta o a un paquete del propio repositorio.
func localSpec(spec string) bool {
	return strings.HasPrefix(spec, "file:") || strings.HasPrefix(spec, "link:") || strings.HasPrefix(spec, "workspace:") || strings.HasPrefix(spec, "portal:")
}

func packageJSONConstraints(c *constraintList, data []byte) error {
	var v struct {
		Deps     map[string]any `json:"dependencies"`
		Dev      map[string]any `json:"devDependencies"`
		Optional map[string]any `json:"optionalDependencies"`
		Peer     map[string]any `json:"peerDependencies"`
	}
	if err := readJSON(data, &v); err != nil {
		return err
	}
	for i, list := range []map[string]any{v.Deps, v.Dev, v.Optional, v.Peer} {
		for _, name := range slices.Sorted(maps.Keys(list)) {
			spec, ok := list[name].(string)
			if !ok || localSpec(spec) {
				continue
			}
			if alias, found := strings.CutPrefix(spec, "npm:"); found { // «npm:otro@^1»: se usa «otro»
				if at := strings.LastIndexByte(alias, '@'); at > 0 {
					name, spec = alias[:at], alias[at+1:]
				}
			}
			c.add(name, spec, i == 1)
		}
	}
	return nil
}

func composerConstraints(c *constraintList, data []byte) error {
	var v struct {
		Require map[string]any `json:"require"`
		Dev     map[string]any `json:"require-dev"`
	}
	// «require»: [] es un objeto vacío escrito por composer.
	if err := readJSON(bytes.ReplaceAll(data, []byte("[]"), []byte("{}")), &v); err != nil {
		return err
	}
	for i, list := range []map[string]any{v.Require, v.Dev} {
		for _, name := range slices.Sorted(maps.Keys(list)) {
			if spec, ok := list[name].(string); ok && strings.Contains(name, "/") { // sin «/»: php y sus extensiones
				c.add(strings.ToLower(name), spec, i == 1)
			}
		}
	}
	return nil
}

func goModConstraints(ctx context.Context, c *constraintList, data []byte) error {
	b := newBuilder()
	if err := parseGoMod(ctx, b, data); err != nil {
		return err
	}
	for _, e := range b.entries {
		if e.direct {
			c.add(e.name, "v"+e.version, false)
		}
	}
	return nil
}

// tomlTables son las claves de cada tabla de un TOML; las tablas en arreglo ([[x]]) se descartan.
func tomlTables(ctx context.Context, data []byte) (map[string]map[string]any, error) {
	p := &tomlReader{ctx: ctx, data: data}
	out := map[string]map[string]any{}
	table, skip := "", false
	for n := 0; ; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		p.skip(true)
		if p.pos >= len(p.data) {
			return out, nil
		}
		if p.peek() == '[' {
			p.pos++
			array := p.peek() == '['
			if array {
				p.pos++
			}
			name, err := p.key()
			if err != nil {
				return nil, err
			}
			if err := p.expect(']'); err != nil {
				return nil, err
			}
			if array {
				if err := p.expect(']'); err != nil {
					return nil, err
				}
			}
			table, skip = name, array
			if !skip && out[table] == nil && len(out) < maxConstraints {
				out[table] = map[string]any{}
			}
			continue
		}
		k, err := p.key()
		if err != nil {
			return nil, err
		}
		if err := p.expect('='); err != nil {
			return nil, err
		}
		p.skip(false)
		v, err := p.value(0)
		if err != nil {
			return nil, err
		}
		if !skip && out[table] != nil {
			out[table][k] = v
		}
	}
}

// cargoKind dice si la tabla es de dependencias y de desarrollo; name viene en las de una sola: [dependencies.serde].
func cargoKind(table string) (name string, dev, ok bool) {
	parts := strings.Split(table, ".")
	kind := func(s string) (bool, bool) {
		switch s {
		case "dependencies", "build-dependencies":
			return false, true
		case "dev-dependencies":
			return true, true
		}
		return false, false
	}
	if dev, ok = kind(parts[len(parts)-1]); ok {
		return "", dev, true
	}
	if len(parts) > 1 {
		if dev, ok = kind(parts[len(parts)-2]); ok {
			return parts[len(parts)-1], dev, true
		}
	}
	return "", false, false
}

// tomlSpec es la restricción de un valor de dependencia: la cadena, o la «version» de la tabla. skip: es una carpeta local.
func tomlSpec(v any) (spec, rename string, skip bool) {
	switch x := v.(type) {
	case string:
		return x, "", false
	case map[string]any:
		if x["path"] != nil && x["version"] == nil {
			return "", "", true
		}
		return tomlString(x["version"]), tomlString(x["package"]), false
	}
	return "", "", false
}

func cargoConstraints(ctx context.Context, c *constraintList, data []byte) error {
	tables, err := tomlTables(ctx, data)
	if err != nil {
		return err
	}
	for _, table := range slices.Sorted(maps.Keys(tables)) {
		one, dev, ok := cargoKind(table)
		if !ok {
			continue
		}
		keys := tables[table]
		if one != "" {
			spec, rename, skip := tomlSpec(map[string]any(keys))
			if !skip {
				if rename != "" {
					one = rename
				}
				c.add(one, spec, dev)
			}
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			name, field, dotted := strings.Cut(key, ".")
			spec, rename, skip := tomlSpec(keys[key])
			if dotted { // «serde.version = "1"»; lo demás («serde.features») no dice nada aquí
				if field != "version" && field != "workspace" {
					continue
				}
				if field == "workspace" {
					spec = ""
				}
			}
			if rename != "" {
				name = rename
			}
			if !skip {
				c.add(name, spec, dev)
			}
		}
	}
	return nil
}

var (
	pepName = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)\s*(?:\[[^\]]*\])?\s*(.*)$`)
	gemLine = regexp.MustCompile(`^gem\s*\(?\s*["']([\w.-]+)["'](.*)$`)
	gemSpec = regexp.MustCompile(`["']((?:~>|>=|<=|!=|=|>|<)?\s*\d[\w.]*)["']`)
)

// requirement apunta una línea de requirements.txt o de una lista de PEP 508.
func (c *constraintList) requirement(line string, dev bool) {
	line = strings.TrimSpace(line[:min(len(line), maxDeclLine)])
	if line == "" || line[0] == '#' || line[0] == '-' {
		return
	}
	line, _, _ = strings.Cut(line, " #")
	line, _, _ = strings.Cut(line, ";") // marcadores de entorno
	line, _, _ = strings.Cut(line, " --")
	m := pepName.FindStringSubmatch(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), "\\")))
	if m == nil {
		return
	}
	spec := strings.TrimSpace(m[2])
	if spec != "" && !strings.ContainsRune("<>=!~(@", rune(spec[0])) {
		return // una ruta o una URL suelta, no un paquete
	}
	if strings.HasPrefix(spec, "@") {
		spec = "" // una URL directa: no es una versión
	}
	c.add(pep503(m[1]), strings.Trim(spec, "() "), dev)
}

func pyprojectConstraints(ctx context.Context, c *constraintList, data []byte) error {
	tables, err := tomlTables(ctx, data)
	if err != nil {
		return err
	}
	list := func(v any, dev bool) {
		items, _ := v.([]any)
		for _, item := range items {
			c.requirement(tomlString(item), dev)
		}
	}
	list(tables["project"]["dependencies"], false)
	for _, table := range []string{"project.optional-dependencies", "dependency-groups"} {
		for _, group := range slices.Sorted(maps.Keys(tables[table])) {
			list(tables[table][group], table == "dependency-groups" || group == "dev" || group == "test")
		}
	}
	for _, table := range slices.Sorted(maps.Keys(tables)) {
		rest, ok := strings.CutPrefix(table, "tool.poetry.")
		if !ok {
			continue
		}
		dev := rest == "dev-dependencies" || strings.HasPrefix(rest, "group.") && rest != "group.main.dependencies"
		if rest != "dependencies" && rest != "dev-dependencies" && !(strings.HasPrefix(rest, "group.") && strings.HasSuffix(rest, ".dependencies")) {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(tables[table])) {
			if spec, _, skip := tomlSpec(tables[table][name]); !skip && !strings.EqualFold(name, "python") {
				c.add(pep503(name), spec, dev)
			}
		}
	}
	return nil
}

func pomConstraints(ctx context.Context, c *constraintList, data []byte) error {
	var cur mavenDep
	n := 0
	err := walkXML(ctx, data, nil, func(stack []string, text string) {
		path := strings.Join(stack[:min(len(stack), 5)], "/")
		switch {
		case len(stack) == 3 && path == "project/dependencies/dependency":
			if n++; n <= maxReferences && cur.group != "" && cur.artifact != "" {
				c.add(cur.group+":"+cur.artifact, cur.version, cur.scope == "test")
			}
			cur = mavenDep{}
		case len(stack) == 4 && strings.HasPrefix(path, "project/dependencies/dependency/"):
			cur.set(stack[3], text)
		}
	})
	if errors.Is(err, context.Canceled) {
		return ctx.Err()
	}
	return err
}
