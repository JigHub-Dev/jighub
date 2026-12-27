// Package lockfile lee archivos de bloqueo de dependencias (y los manifiestos que dicen una versión exacta) y los reduce a una lista de paquetes con los nombres y las
// versiones tal como los usa OSV. Es puro: sin base de datos, sin red y sin ejecutar nada del proyecto.
//
// El contenido es entrada hostil: hay tope de tamaño (MaxBytes), de paquetes, de aristas y de anidado, y el coste es
// lineal en el tamaño del archivo. Lo que un formato no dice (quién es directo, quién es de desarrollo, quién depende de
// quién) queda en su valor cero.
package lockfile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/ajeno"
)

// Package es un paquete del que depende un archivo de bloqueo.
type Package struct {
	Ecosystem string // como en OSV: "npm", "Go", "crates.io", "PyPI", "RubyGems", "Maven", "Packagist", "NuGet"
	Name      string // canónico para OSV (PyPI normalizado PEP 503; Maven "grupo:artefacto"; Go: ruta del módulo)
	Version   string // como la compara OSV (Go sin la "v")
	Direct    bool
	Dev       bool
	Requires  []string // "nombre@versión" de otros paquetes del mismo archivo; vacío si el formato no lo dice
	License   string   // tal como la escribe el archivo; vacío si no la dice (license.go)
}

// File es lo leído de un archivo de bloqueo. Truncated dice que se alcanzó algún tope y falta algo.
type File struct {
	Ecosystem string
	Packages  []Package
	Truncated bool
}

// MaxBytes es el tamaño máximo de un archivo de bloqueo.
const MaxBytes = 20 << 20

const (
	maxPackages = 50_000
	maxEdges    = 200_000
	maxName     = 300
	maxVersion  = 128
	// maxJSONObjects y maxJSONValues acotan lo que se construye de un archivo JSON: en 20 MiB caben millones de «{}», y cada uno
	// ocupa en memoria muchas veces lo que en el archivo.
	maxJSONObjects = 300_000
	maxJSONValues  = 1_500_000
)

var (
	errTooLarge = errors.New("lockfile: el archivo supera el tamaño máximo")  // idioma: no
	errUnknown  = errors.New("lockfile: formato no reconocido")               // idioma: no
	errTooMany  = errors.New("lockfile: el archivo trae demasiadas entradas") // idioma: no
)

// readJSON es json.Unmarshal de un archivo que no pasa de maxJSONObjects objetos ni de maxJSONValues valores.
func readJSON(data []byte, v any) error {
	objects, values, quoted := 0, 0, false
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && c == '{':
			objects++
		case !quoted && c == ',':
			values++
		}
	}
	if objects > maxJSONObjects || values > maxJSONValues {
		return errTooMany
	}
	return json.Unmarshal(data, v)
}

type format struct {
	ecosystem string
	parse     func(ctx context.Context, b *builder, data []byte) error
}

// formatOf elige el formato por el nombre del archivo (sin carpetas).
func formatOf(base string) (format, bool) {
	switch base {
	case "package-lock.json", "npm-shrinkwrap.json":
		return format{"npm", parseNPM}, true
	case "pnpm-lock.yaml":
		return format{"npm", parsePnpm}, true
	case "yarn.lock":
		return format{"npm", parseYarn}, true
	case "go.mod":
		return format{"Go", parseGoMod}, true
	case "Cargo.lock":
		return format{"crates.io", parseCargo}, true
	case "poetry.lock":
		return format{"PyPI", parsePoetry}, true
	case "uv.lock":
		return format{"PyPI", parseUV}, true
	case "Pipfile.lock":
		return format{"PyPI", parsePipfile}, true
	case "Gemfile.lock":
		return format{"RubyGems", parseGemfile}, true
	case "pom.xml":
		return format{"Maven", parsePOM}, true
	case "composer.lock":
		return format{"Packagist", parseComposer}, true
	case "packages.lock.json":
		return format{"NuGet", parseNuGet}, true
	}
	switch {
	case strings.HasSuffix(base, "gradle.lockfile"):
		return format{"Maven", parseGradle}, true
	case strings.HasPrefix(base, "packages.") && strings.HasSuffix(base, ".lock.json"):
		return format{"NuGet", parseNuGet}, true
	case strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt"):
		return format{"PyPI", requirementsParser(base)}, true
	}
	return declaredFormat(base)
}

// Pattern casa las rutas cuyo nombre puede ser de dependencias. Vale para PostgreSQL (`~`) y para regexp: es un filtro previo
// para no traer todas las rutas de un @N; manda Recognizes.
const Pattern = `(^|/)(package-lock\.json|npm-shrinkwrap\.json|pnpm-lock\.yaml|yarn\.lock|go\.mod|Cargo\.lock|poetry\.lock|uv\.lock|Pipfile\.lock|Gemfile\.lock|Gemfile|pom\.xml|composer\.lock|composer\.json|build\.gradle|build\.gradle\.kts|Directory\.Packages\.props|Directory\.Build\.props|packages\.config|[^/]*gradle\.lockfile|packages\.[^/]*lock\.json|requirements[^/]*\.txt|[^/]*\.versions\.toml|[^/]*\.(csproj|fsproj|vbproj))$`

// ignoredDirs son carpetas de dependencias instaladas, cachés y datos de prueba: sus archivos no son del proyecto.
var ignoredDirs = map[string]bool{
	"node_modules": true, "vendor": true, "bower_components": true, "jspm_packages": true,
	".git": true, ".jig": true, ".yarn": true, ".pnpm-store": true,
	".venv": true, "venv": true, "site-packages": true, "__pycache__": true,
	".gradle": true, ".m2": true, "testdata": true,
}

// IgnoredPattern casa las rutas que Ignored rechaza. Vale para PostgreSQL (`~`) y para regexp: con él una consulta las quita
// antes de su LIMIT.
var IgnoredPattern = func() string {
	names := make([]string, 0, len(ignoredDirs))
	for dir := range ignoredDirs {
		names = append(names, regexp.QuoteMeta(dir))
	}
	slices.Sort(names)
	return `(^|/)(` + strings.Join(names, "|") + `)/`
}()

// Ignored dice si la ruta está en una carpeta que no es del proyecto (copias de terceros, datos de prueba).
func Ignored(path string) bool {
	parts := strings.Split(path, "/")
	for _, dir := range parts[:len(parts)-1] {
		if ignoredDirs[dir] {
			return true
		}
	}
	return false
}

// Recognizes dice si la ruta (con "/") es un archivo de dependencias del proyecto que Parse sabe leer: de bloqueo o manifiesto.
func Recognizes(path string) bool {
	for {
		dir, rest, found := strings.Cut(path, "/")
		if !found {
			break
		}
		if ignoredDirs[dir] {
			return false
		}
		path = rest
	}
	_, ok := formatOf(path)
	return ok
}

// Parse lee un archivo de bloqueo. El formato sale del nombre del archivo; los paquetes salen ordenados y sin repetir.
func Parse(ctx context.Context, path string, data []byte) (file File, err error) {
	base := path[strings.LastIndexByte(path, '/')+1:]
	f, ok := formatOf(base)
	if !ok {
		return File{}, errUnknown
	}
	if len(data) > MaxBytes {
		return File{}, errTooLarge
	}
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	defer ajeno.Red("lockfile", func(e error) { file, err = File{}, fmt.Errorf("lockfile: %s: %w", base, e) })
	b := newBuilder()
	if err := f.parse(ctx, b, bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))); err != nil {
		return File{}, fmt.Errorf("lockfile: %s: %w", base, err)
	}
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	return b.file(f.ecosystem), nil
}
