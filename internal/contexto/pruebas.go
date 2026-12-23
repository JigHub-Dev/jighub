// Package contexto junta lo que hay que leer antes de tocar unos archivos: sus pruebas y el paquete de contexto de una tarea.
// Todo sale de la lista de archivos, del índice y de leer unos pocos textos: no compila ni ejecuta nada del proyecto, así que
// lo que dice es por convención, no por haber medido qué cubre qué.
package contexto

import (
	"bytes"
	"cmp"
	"path"
	"slices"
	"strings"

	"jighub/internal/resumenrev"
	"jighub/internal/symbols"
)

const (
	// MaxTargets son los archivos por los que se pregunta a la vez; MaxTests, las pruebas que se dan.
	MaxTargets = 20
	MaxTests   = 30
	// maxPerFolder son las que se admiten de un archivo solo por estar en su carpeta: en una grande serían todas.
	maxPerFolder = 8
	// maxProbed son las pruebas cuyo texto se lee para ver qué importan, con maxProbeSize de cada una y maxProbeBytes entre todas.
	maxProbed     = 80
	maxProbeSize  = 256 << 10
	maxProbeBytes = 4 << 20
)

// Por qué una prueba va con un archivo, de más a menos seguro.
const (
	WhyName   = "nombre"  // se llama como él
	WhyInline = "dentro"  // el propio archivo lleva sus pruebas (Rust)
	WhyImport = "importa" // lo importa, o importa su paquete
	WhyFolder = "carpeta" // está en su carpeta o en la de pruebas de su módulo
)

var whyRank = map[string]int{WhyName: 0, WhyInline: 1, WhyImport: 2, WhyFolder: 3}

// File es un archivo del proyecto.
type File struct {
	Path string
	Size int64
}

// Reader lee hasta max bytes de un archivo; whole es false si no llegó entero.
type Reader func(path string, max int) (data []byte, whole bool)

// Test es un archivo de pruebas y de cuáles de los preguntados.
type Test struct {
	Path string   `json:"path"`
	Why  string   `json:"why"` // nombre | dentro | importa | carpeta (la razón más fuerte)
	For  []string `json:"for"`
}

// Tests son las pruebas halladas.
type Tests struct {
	Tests []Test
	// Untested son los preguntados de los que se esperarían pruebas y no se halló ninguna.
	Untested  []string
	Truncated bool // hay más de las que van
	Partial   bool // no se pudo mirar qué importan todas
}

// Expand cambia cada carpeta de paths por sus archivos de código que no son pruebas, y deja el resto como viene (un archivo que
// todavía no existe también se puede preguntar). Se queda en MaxTargets; cut dice si sobraban.
func Expand(files []File, paths []string) (out []string, cut bool) {
	seen := map[string]bool{}
	add := func(p string) bool {
		if seen[p] {
			return true
		}
		if len(out) >= MaxTargets {
			cut = true
			return false
		}
		seen[p] = true
		out = append(out, p)
		return true
	}
	for _, p := range paths {
		exact := slices.ContainsFunc(files, func(f File) bool { return f.Path == p })
		prefix, inside := p+"/", false
		if !exact {
			for _, f := range files {
				if !strings.HasPrefix(f.Path, prefix) {
					continue
				}
				inside = true
				if resumenrev.NeedsTests(f.Path) && !add(f.Path) {
					break
				}
			}
		}
		if !inside {
			add(p)
		}
	}
	return out, cut
}

// RelatedTests dice qué archivos de pruebas van con los targets: por nombre y carpeta (las convenciones de cada lenguaje) y por
// lo que importan.
func RelatedTests(files []File, targets []string, read Reader) Tests {
	have, dirs := map[string]bool{}, map[string]bool{}
	var tests []string
	for _, f := range files {
		have[f.Path] = true
		for d := path.Dir(f.Path); d != "." && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
		if resumenrev.IsTest(f.Path) {
			tests = append(tests, f.Path)
		}
	}
	type pair struct{ test, target string }
	best := map[pair]string{}
	set := func(test, target, why string) {
		k := pair{test, target}
		if old, ok := best[k]; !ok || whyRank[why] < whyRank[old] {
			best[k] = why
		}
	}
	var code []string // los preguntados de los que se buscan pruebas
	for _, t := range targets {
		if !resumenrev.NeedsTests(t) {
			continue
		}
		code = append(code, t)
		for _, test := range tests {
			switch {
			case !resumenrev.Covers(test, t):
			case resumenrev.SameName(test, t):
				set(test, t, WhyName)
			default:
				set(test, t, WhyFolder)
			}
		}
		if have[t] && symbols.LangOf(t) == symbols.Rust {
			if data, _ := read(t, maxProbeSize); bytes.Contains(data, []byte("#[cfg(test)]")) {
				set(t, t, WhyInline)
			}
		}
	}

	out := Tests{}
	// Lo que importan: primero las más cercanas a lo preguntado, que son las que más probablemente lo traigan.
	var probe []string
	for _, test := range tests {
		if slices.ContainsFunc(code, func(t string) bool { return resumenrev.SameFamily(test, t) && best[pair{test, t}] != WhyName }) {
			probe = append(probe, test)
		}
	}
	near := func(test string) int {
		n := 0
		for _, t := range code {
			n = max(n, shared(path.Dir(test), path.Dir(t)))
		}
		return n
	}
	slices.SortStableFunc(probe, func(a, b string) int { return cmp.Or(cmp.Compare(near(b), near(a)), strings.Compare(a, b)) })
	if len(probe) > maxProbed {
		probe, out.Partial = probe[:maxProbed], true
	}
	mods := map[string][]byte{}
	tree := symbols.Tree{
		Stat: func(p string) string {
			switch {
			case have[p]:
				return symbols.StatFile
			case dirs[p]:
				return symbols.StatDir
			}
			return ""
		},
		Read: func(p string) []byte {
			data, seen := mods[p]
			if !seen {
				data, _ = read(p, maxProbeSize)
				mods[p] = data
			}
			return data
		},
	}
	spent := 0
	for _, test := range probe {
		if spent >= maxProbeBytes {
			out.Partial = true
			break
		}
		data, whole := read(test, maxProbeSize)
		spent += len(data)
		out.Partial = out.Partial || !whole
		for _, im := range symbols.ResolveImports(test, data, tree) {
			if im.Path == "" {
				continue
			}
			for _, t := range code {
				if t != test && resumenrev.SameFamily(test, t) && (im.Path == t || im.Dir && im.Path != "." && im.Path == path.Dir(t)) {
					set(test, t, WhyImport)
				}
			}
		}
	}

	// De cada archivo, pocas de las que solo comparten carpeta.
	keys := make([]pair, 0, len(best))
	for k := range best {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b pair) int {
		return cmp.Or(cmp.Compare(whyRank[best[a]], whyRank[best[b]]), strings.Compare(a.target, b.target), strings.Compare(a.test, b.test))
	})
	folder, at, tested := map[string]int{}, map[string]int{}, map[string]bool{}
	for _, k := range keys {
		why := best[k]
		tested[k.target] = true
		if why == WhyFolder {
			if folder[k.target] >= maxPerFolder {
				out.Truncated = true
				continue
			}
			folder[k.target]++
		}
		i, found := at[k.test]
		if !found {
			if len(out.Tests) >= MaxTests {
				out.Truncated = true
				continue
			}
			i = len(out.Tests)
			at[k.test] = i
			out.Tests = append(out.Tests, Test{Path: k.test, Why: why})
		}
		out.Tests[i].For = append(out.Tests[i].For, k.target)
	}
	for _, t := range code {
		if !tested[t] {
			out.Untested = append(out.Untested, t)
		}
	}
	return out
}

// shared es cuántos tramos iniciales comparten dos carpetas.
func shared(a, b string) int {
	if a == "." || b == "." {
		return 0
	}
	x, y := strings.Split(a, "/"), strings.Split(b, "/")
	n := 0
	for n < len(x) && n < len(y) && x[n] == y[n] {
		n++
	}
	return n
}
