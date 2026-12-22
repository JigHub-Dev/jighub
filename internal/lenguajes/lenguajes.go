// Package lenguajes reparte los bytes de un árbol de archivos entre los lenguajes en que están escritos, para la barra de
// «Lenguajes» de la portada de un proyecto.
//
// Solo mira nombres y tamaños (lo que entrega `tree`): el lenguaje sale de chroma por nombre de archivo (internal/highlight) y
// el tamaño es el del archivo. No cuenta lo que no es código del proyecto: binarios, carpetas de dependencias o de salida
// (vendor, node_modules, dist), código generado, lockfiles, la documentación (Markdown y texto plano) y los datos o la
// configuración (JSON, YAML, TOML, XML, CSV, INI, .env, .gitignore, go.mod).
package lenguajes

import (
	"path"
	"sort"
	"strings"

	"jighub/internal/highlight"
	"jighub/internal/licencia"
)

// Otros es el nombre del grupo de lo que tiene extensión pero ningún lenguaje conocido, y de los lenguajes que no caben en la barra.
const Otros = "Otros"

// carpetasExcluidas no se recorren: son dependencias o resultados de compilar, no código del proyecto.
var carpetasExcluidas = map[string]bool{"vendor": true, "node_modules": true, "dist": true}

// CarpetaExcluida dice si una carpeta, por su nombre, queda fuera del cálculo (y no hace falta ni listarla).
func CarpetaExcluida(nombre string) bool { return carpetasExcluidas[nombre] }

// extensiones de lo que no es texto, o es texto que nadie escribió a mano.
var extensionesBinarias = set(
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".ico", ".icns", ".bmp", ".tif", ".tiff", ".psd", ".svg",
	".woff", ".woff2", ".ttf", ".otf", ".eot",
	".zip", ".gz", ".tgz", ".tar", ".bz2", ".xz", ".zst", ".7z", ".rar", ".jar", ".war", ".apk", ".ipa", ".dmg", ".iso",
	".exe", ".dll", ".so", ".dylib", ".a", ".o", ".obj", ".lib", ".bin", ".class", ".wasm", ".pyc", ".pyo", ".node", ".rlib",
	".mp3", ".mp4", ".m4a", ".mov", ".avi", ".mkv", ".wav", ".flac", ".ogg", ".webm", ".aac",
	".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".key", ".pages", ".numbers",
	".db", ".sqlite", ".sqlite3", ".parquet", ".pb", ".onnx", ".pt", ".ipynb", ".map", ".lockb", ".DS_Store",
)

// sufijos de código generado o minimizado.
var sufijosGenerados = []string{"_templ.go", ".sql.go", ".pb.go", ".pb.gw.go", ".min.js", ".min.css", ".min.mjs", ".bundle.js"}

// lockfiles por nombre de archivo (en minúsculas) y por extensión .lock.
var lockfiles = set(
	"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "npm-shrinkwrap.json", "cargo.lock", "go.sum", "composer.lock",
	"gemfile.lock", "poetry.lock", "pipfile.lock", "bun.lockb", "flake.lock", "mix.lock", "pubspec.lock", "podfile.lock",
	"packages.lock.json", "gradle.lockfile",
)

// sinCodigo son los «lenguajes» que no son de programación: documentación (prosa) y datos o configuración. No cuentan en la barra:
// un `docs/` grande o un JSON de 1 MB taparían el código (GitHub hace lo mismo con los tipos «prose» y «data» de linguist).
var sinCodigo = set("Markdown", "Texto", "JSON", "YAML", "TOML", "XML", "CSV", "INI", "Dotenv", "Ignore", "Go Module")

func set(v ...string) map[string]bool {
	m := make(map[string]bool, len(v))
	for _, s := range v {
		m[strings.ToLower(s)] = true
	}
	return m
}

// EnCarpetaExcluida dice si alguna carpeta de una ruta está excluida.
func EnCarpetaExcluida(ruta string) bool {
	for _, seg := range strings.Split(path.Dir(ruta), "/") {
		if carpetasExcluidas[seg] {
			return true
		}
	}
	return false
}

// Clasificar dice a qué lenguaje cuenta un archivo según su ruta. cuenta es false si no entra en el reparto (binario, generado,
// lockfile, documentación, datos, vacío, licencia, o sin extensión y sin lenguaje conocido).
func Clasificar(ruta string, tam int64) (lenguaje string, cuenta bool) {
	if tam <= 0 || EnCarpetaExcluida(ruta) {
		return "", false
	}
	nombre := path.Base(ruta)
	bajo := strings.ToLower(nombre)
	ext := path.Ext(bajo)
	if extensionesBinarias[ext] || lockfiles[bajo] || (ext == ".lock") {
		return "", false
	}
	for _, suf := range sufijosGenerados {
		if strings.HasSuffix(bajo, suf) {
			return "", false
		}
	}
	if licencia.EsArchivoDeLicencia(nombre) {
		return "", false
	}
	l := highlight.Lenguaje(nombre)
	switch {
	case sinCodigo[strings.ToLower(l)]:
		return "", false
	case l != "":
		return l, true
	case ext != "" && ext != bajo: // «.algo» sin más es un archivo de configuración oculto, no una extensión
		return Otros, true
	}
	return "", false // README, Procfile, NOTICE: sin extensión ni lenguaje, no se sabe qué son
}

// Desglose son los bytes y archivos de cada lenguaje en un árbol (o en una carpeta).
type Desglose struct {
	Bytes    map[string]int64
	Archivos map[string]int
}

// Sumar añade un archivo al desglose.
func (d *Desglose) Sumar(lenguaje string, tam int64) {
	if d.Bytes == nil {
		d.Bytes, d.Archivos = map[string]int64{}, map[string]int{}
	}
	d.Bytes[lenguaje] += tam
	d.Archivos[lenguaje]++
}

// SumarDesglose añade otro desglose entero.
func (d *Desglose) SumarDesglose(o Desglose) {
	if d.Bytes == nil && len(o.Bytes) > 0 {
		d.Bytes, d.Archivos = map[string]int64{}, map[string]int{}
	}
	for k, v := range o.Bytes {
		d.Bytes[k] += v
		d.Archivos[k] += o.Archivos[k]
	}
}

// Total son los bytes contados.
func (d Desglose) Total() int64 {
	var t int64
	for _, v := range d.Bytes {
		t += v
	}
	return t
}

// Parte es un lenguaje en el reparto, con su porcentaje de los bytes contados.
type Parte struct {
	Nombre     string
	Bytes      int64
	Archivos   int
	Porcentaje float64 // de 0 a 100
}

// Partes ordena el desglose de mayor a menor y deja a lo más max partes: los lenguajes que sobran se suman a «Otros», que va
// siempre al final. Devuelve nil si no hay bytes.
func Partes(d Desglose, max int) []Parte {
	total := d.Total()
	if total == 0 {
		return nil
	}
	var propias []Parte
	var otros Parte
	otros.Nombre = Otros
	for n, b := range d.Bytes {
		if n == Otros {
			otros.Bytes += b
			otros.Archivos += d.Archivos[n]
			continue
		}
		propias = append(propias, Parte{Nombre: n, Bytes: b, Archivos: d.Archivos[n]})
	}
	sort.Slice(propias, func(i, j int) bool {
		if propias[i].Bytes != propias[j].Bytes {
			return propias[i].Bytes > propias[j].Bytes
		}
		return propias[i].Nombre < propias[j].Nombre
	})
	if max < 2 {
		max = 2
	}
	if len(propias) > max-1 {
		for _, p := range propias[max-1:] {
			otros.Bytes += p.Bytes
			otros.Archivos += p.Archivos
		}
		propias = propias[:max-1]
	}
	if otros.Bytes > 0 {
		propias = append(propias, otros)
	}
	for i := range propias {
		propias[i].Porcentaje = float64(propias[i].Bytes) * 100 / float64(total)
	}
	return propias
}
