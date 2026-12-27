// Package fichaproyecto resume un árbol para quien llega a trabajar en él: qué carpetas hay, dónde están las guías, qué licencia
// tiene y cómo se prueba. Solo lee: no ejecuta nada del proyecto. Todo lo que sale de él lo escribió cualquiera, así que va con
// topes y con las claves tapadas.
package fichaproyecto

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/claves"
	"jighub/internal/lenguajes"
	"jighub/internal/licencia"
)

const (
	maxDirs      = 40
	maxRootFiles = 60
	maxGuides    = 30
	// maxOtherLicenses son las licencias de subcarpetas que se reconocen.
	maxOtherLicenses = 20
	maxManifests     = 12
	maxCommands      = 40
	maxCommand       = 300 // runas de una orden
	maxManifest      = 256 << 10
)

// File es un archivo del árbol.
type File struct {
	Path string
	Size int64
}

// ProjectDir es una carpeta de la raíz con todo lo de dentro. Language es el que más pesa; External, que son dependencias o generado.
type ProjectDir struct {
	Path     string `json:"path"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Language string `json:"language,omitempty"`
	External bool   `json:"external,omitempty"`
}

// ProjectLicense es un archivo de licencia y lo que se reconoce en él.
type ProjectLicense struct {
	File string `json:"file"`
	// Label es «MIT», «parecida a MIT», «personalizada», «vacía» o «sin leer».
	Label string `json:"label"`
}

// ProjectCommand es una orden para probar o construir. Declared: la escribió el proyecto en jig.toml; si no, se deduce de un manifiesto.
type ProjectCommand struct {
	Kind     string `json:"kind"` // test | check | build | lint | verify
	Run      string `json:"run"`
	From     string `json:"from"`
	Declared bool   `json:"declared"`
}

// ProjectCard es el resumen del árbol.
type ProjectCard struct {
	Files     int             `json:"files"`
	Bytes     int64           `json:"bytes"`
	Dirs      []ProjectDir    `json:"dirs"`
	RootFiles []string        `json:"root_files"`
	Guides    []string        `json:"guides"`
	License   *ProjectLicense `json:"license,omitempty"`
	// OtherLicenses son las de las subcarpetas (código de otros copiado dentro), como mucho una por carpeta.
	OtherLicenses []ProjectLicense `json:"other_licenses,omitempty"`
	Commands      []ProjectCommand `json:"commands"`
	Truncated     bool             `json:"truncated,omitempty"`
}

// Read devuelve el contenido entero de un archivo; false si no se puede o pasa de max.
type Read func(path string, max int) ([]byte, bool)

// agentGuide dice si un archivo es una guía para agentes, esté donde esté.
func agentGuide(base string) bool {
	switch strings.ToLower(base) {
	case "agents.md", "claude.md", "gemini.md", ".cursorrules", "copilot-instructions.md":
		return true
	}
	return false
}

// rootGuide son las guías que solo cuentan en la raíz o en docs/.
func rootGuide(base string) bool {
	switch strings.ToLower(base) {
	case "readme", "readme.md", "readme.markdown", "readme.txt", "readme.rst", "readme.adoc", "readme.org", "contributing", "contributing.md",
		"contribuir.md", "codeowners", "jig.toml", "security.md", "architecture.md", "arquitectura.md":
		return true
	}
	return false
}

// Build resume files.
func Build(files []File, read Read) ProjectCard {
	c := ProjectCard{Dirs: []ProjectDir{}, RootFiles: []string{}, Guides: []string{}, Commands: []ProjectCommand{}}
	dirs := map[string]*ProjectDir{}
	byLang := map[string]*lenguajes.Desglose{}
	exists := map[string]bool{}
	var root, agents, others, manifests []string
	nested := map[string][]string{} // archivos de licencia por subcarpeta
	var attrs lenguajes.Atributos
	for _, f := range files {
		if f.Path == lenguajes.ArchivoAtributos {
			if b, _ := read(f.Path, lenguajes.MaxAtributos); len(b) > 0 {
				attrs = lenguajes.LeerAtributos(b)
			}
			break
		}
	}
	for _, f := range files {
		c.Files++
		c.Bytes += f.Size
		exists[f.Path] = true
		top, rest, inDir := strings.Cut(f.Path, "/")
		base := path.Base(f.Path)
		if inDir {
			d := dirs[top]
			if d == nil {
				d = &ProjectDir{Path: top, External: lenguajes.CarpetaExcluida(top)}
				dirs[top], byLang[top] = d, &lenguajes.Desglose{}
			}
			d.Files++
			d.Bytes += f.Size
			if lang, counts := attrs.Clasificar(f.Path, rest, f.Size); counts {
				byLang[top].Sumar(lang, f.Size)
			}
		} else {
			root = append(root, f.Path)
		}
		if lenguajes.EnCarpetaExcluida(f.Path) {
			continue
		}
		if inDir && licencia.EsArchivoDeLicencia(base) {
			nested[path.Dir(f.Path)] = append(nested[path.Dir(f.Path)], base)
		}
		switch {
		case agentGuide(base):
			agents = append(agents, f.Path)
		case rootGuide(base) && (!inDir || strings.EqualFold(top, "docs") && !strings.Contains(rest, "/") || strings.HasPrefix(strings.ToLower(base), "readme") && !strings.Contains(rest, "/")):
			others = append(others, f.Path)
		}
		if isManifest(base) && strings.Count(f.Path, "/") <= 1 {
			manifests = append(manifests, f.Path)
		}
	}
	for name, d := range dirs {
		if parts := lenguajes.Partes(*byLang[name], 6); len(parts) > 0 {
			d.Language = parts[0].Nombre
		}
		c.Dirs = append(c.Dirs, *d)
	}
	sort.Slice(c.Dirs, func(i, j int) bool {
		a, b := c.Dirs[i], c.Dirs[j]
		if a.External != b.External {
			return b.External
		}
		if a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		return a.Path < b.Path
	})
	// Primero las de la raíz y, dentro de cada grupo, por nombre; las de agentes van delante.
	byDepth := func(a, b string) int {
		if x, y := strings.Count(a, "/"), strings.Count(b, "/"); x != y {
			return x - y
		}
		return strings.Compare(a, b)
	}
	slices.SortFunc(agents, byDepth)
	slices.SortFunc(others, byDepth)
	slices.Sort(root)
	slices.SortFunc(manifests, byDepth)
	c.Guides = append(append(c.Guides, agents...), others...)
	c.RootFiles = append(c.RootFiles, root...)
	c.Dirs, c.Truncated = cut(c.Dirs, maxDirs, c.Truncated)
	c.RootFiles, c.Truncated = cut(c.RootFiles, maxRootFiles, c.Truncated)
	c.Guides, c.Truncated = cut(c.Guides, maxGuides, c.Truncated)
	manifests, c.Truncated = cut(manifests, maxManifests, c.Truncated)

	c.License = license(root, read)
	folders := make([]string, 0, len(nested))
	for dir := range nested {
		folders = append(folders, dir)
	}
	slices.Sort(folders)
	folders, c.Truncated = cut(folders, maxOtherLicenses, c.Truncated)
	for _, dir := range folders {
		if l := license(nested[dir], func(name string, max int) ([]byte, bool) { return read(dir+"/"+name, max) }); l != nil {
			l.File = dir + "/" + l.File
			c.OtherLicenses = append(c.OtherLicenses, *l)
		}
	}
	if exists["jig.toml"] {
		if text, ok := readText(read, "jig.toml"); ok {
			c.Commands = append(c.Commands, jigCommands(text)...)
		}
	}
	for _, m := range manifests {
		c.Commands = append(c.Commands, manifestCommands(m, exists, read)...)
	}
	c.Commands, c.Truncated = cut(c.Commands, maxCommands, c.Truncated)
	return c
}

func cut[T any](list []T, max int, truncated bool) ([]T, bool) {
	if len(list) > max {
		return list[:max], true
	}
	return list, truncated
}

// readText lee un archivo de texto con las claves tapadas.
func readText(read Read, file string) (string, bool) {
	b, ok := read(file, maxManifest)
	if !ok || !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
		return "", false
	}
	return claves.RedactFile(strings.ReplaceAll(string(b), "\r\n", "\n"))
}

func license(root []string, read Read) *ProjectLicense {
	name, ok := licencia.ElegirArchivo(root)
	if !ok {
		return nil
	}
	b, ok := read(name, maxManifest)
	if !ok {
		return &ProjectLicense{File: name, Label: "sin leer"} // idioma: no
	}
	r := licencia.Detectar(b)
	if r.Nivel == licencia.Vacia {
		return &ProjectLicense{File: name, Label: "vacía"} // idioma: no
	}
	return &ProjectLicense{File: name, Label: r.Etiqueta()}
}

// short deja una orden en una línea y con tope.
func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxCommand {
		return string(r[:maxCommand]) + "…"
	}
	return s
}

// jigCommands son las órdenes de `[commands]` y la de `[verify]`, leídas por líneas: basta con las cadenas de una línea, que
// es como se escriben. Lo demás de jig.toml lo interpreta jig.
func jigCommands(text string) []ProjectCommand {
	var out []ProjectCommand
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			section, _, _ = strings.Cut(line, "#")
			section = strings.TrimSpace(section)
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		kind := ""
		switch {
		case section == "[commands]" && (key == "test" || key == "check" || key == "build" || key == "lint"):
			kind = key
		case section == "[verify]" && key == "command":
			kind = "verify"
		default:
			continue
		}
		if run := tomlString(strings.TrimSpace(value)); run != "" {
			out = append(out, ProjectCommand{Kind: kind, Run: short(run), From: "jig.toml", Declared: true})
		}
	}
	return out
}

// tomlString es una cadena de una línea ("…" o '…'), con lo que venga detrás (un comentario) fuera; vacío si es otra cosa.
func tomlString(v string) string {
	if strings.HasPrefix(v, `"""`) || strings.HasPrefix(v, "'''") {
		return ""
	}
	if rest, ok := strings.CutPrefix(v, "'"); ok {
		s, _, closed := strings.Cut(rest, "'")
		if !closed {
			return ""
		}
		return s
	}
	if !strings.HasPrefix(v, `"`) {
		return ""
	}
	for i := 1; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case '"':
			s, err := strconv.Unquote(v[:i+1])
			if err != nil {
				return v[1:i]
			}
			return s
		}
	}
	return ""
}

func isManifest(base string) bool {
	switch base {
	case "go.mod", "Cargo.toml", "package.json", "Makefile", "pyproject.toml", "pytest.ini", "tox.ini", "pom.xml", "build.gradle",
		"build.gradle.kts", "Gemfile", "mix.exs":
		return true
	}
	return false
}

// plainDir son las carpetas que se pueden poner tal cual en una orden de shell.
var plainDir = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

var makeTarget = regexp.MustCompile(`(?m)^(test|build|lint|check):([^=]|$)`)

// manifestCommands son las órdenes habituales de un manifiesto. Las órdenes son siempre nuestras: del archivo solo sale qué
// hay, nunca el texto que ejecuta.
func manifestCommands(file string, exists map[string]bool, read Read) []ProjectCommand {
	dir, base := path.Split(file)
	dir = strings.TrimSuffix(dir, "/")
	if dir != "" && !plainDir.MatchString(dir) {
		return nil
	}
	has := func(name string) bool {
		if dir == "" {
			return exists[name]
		}
		return exists[dir+"/"+name]
	}
	var out []ProjectCommand
	add := func(kind, run string) {
		if dir != "" {
			run = "cd " + dir + " && " + run
		}
		out = append(out, ProjectCommand{Kind: kind, Run: run, From: file})
	}
	switch base {
	case "go.mod":
		add("build", "go build ./...")
		add("test", "go test ./...")
	case "Cargo.toml":
		add("build", "cargo build")
		add("test", "cargo test")
	case "package.json":
		text, ok := readText(read, file)
		if !ok {
			return nil
		}
		var pkg struct {
			Scripts map[string]json.RawMessage `json:"scripts"`
		}
		if json.Unmarshal([]byte(text), &pkg) != nil {
			return nil
		}
		tool := "npm"
		switch {
		case has("pnpm-lock.yaml"):
			tool = "pnpm"
		case has("yarn.lock"):
			tool = "yarn"
		case has("bun.lock") || has("bun.lockb"):
			tool = "bun"
		}
		for _, kind := range []string{"build", "test", "lint"} {
			if _, found := pkg.Scripts[kind]; found {
				add(kind, tool+" run "+kind)
			}
		}
	case "Makefile":
		text, ok := readText(read, file)
		if !ok {
			return nil
		}
		seen := map[string]bool{}
		for _, m := range makeTarget.FindAllStringSubmatch(text, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				add(m[1], "make "+m[1])
			}
		}
	case "pytest.ini", "tox.ini":
		add("test", "pytest")
	case "pyproject.toml":
		if !has("pytest.ini") && !has("tox.ini") {
			add("test", "pytest")
		}
	case "pom.xml":
		add("test", "mvn test")
	case "build.gradle", "build.gradle.kts":
		tool := "gradle"
		if has("gradlew") {
			tool = "./gradlew"
		}
		add("test", tool+" test")
	case "Gemfile":
		for p := range exists {
			if strings.HasPrefix(p, strings.TrimPrefix(dir+"/spec/", "/")) {
				add("test", "bundle exec rspec")
				break
			}
		}
	case "mix.exs":
		add("test", "mix test")
	}
	return out
}
