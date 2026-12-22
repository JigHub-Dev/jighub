// Package lockfile lee archivos de bloqueo de dependencias y los reduce a una lista de paquetes con los nombres y las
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
	"strings"
)

// Package es un paquete del que depende un archivo de bloqueo.
type Package struct {
	Ecosystem string // como en OSV: "npm", "Go", "crates.io", "PyPI", "RubyGems", "Maven", "Packagist", "NuGet"
	Name      string // canónico para OSV (PyPI normalizado PEP 503; Maven "grupo:artefacto"; Go: ruta del módulo)
	Version   string // como la compara OSV (Go sin la "v")
	Direct    bool
	Dev       bool
	Requires  []string // "nombre@versión" de otros paquetes del mismo archivo; vacío si el formato no lo dice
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
	errTooLarge = errors.New("lockfile: el archivo supera el tamaño máximo")
	errUnknown  = errors.New("lockfile: formato no reconocido")
	errTooMany  = errors.New("lockfile: el archivo trae demasiadas entradas")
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
	return format{}, false
}

// ignoredDirs son carpetas de dependencias instaladas, cachés y datos de prueba: sus archivos no son del proyecto.
var ignoredDirs = map[string]bool{
	"node_modules": true, "vendor": true, "bower_components": true, "jspm_packages": true,
	".git": true, ".jig": true, ".yarn": true, ".pnpm-store": true,
	".venv": true, "venv": true, "site-packages": true, "__pycache__": true,
	".gradle": true, ".m2": true, "testdata": true,
}

// Recognizes dice si la ruta (con "/") es un archivo de bloqueo del proyecto que Parse sabe leer.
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
	defer func() {
		if r := recover(); r != nil {
			file, err = File{}, fmt.Errorf("lockfile: %s: no se pudo leer: %v", base, r)
		}
	}()
	b := newBuilder()
	if err := f.parse(ctx, b, bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))); err != nil {
		return File{}, fmt.Errorf("lockfile: %s: %w", base, err)
	}
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	return b.file(f.ecosystem), nil
}
