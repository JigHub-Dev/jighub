// Package testresults guarda los resultados de pruebas que jighub RECIBE en XML JUnit, sobre un @N o sobre una versión de
// propuesta (docs/diseno/RESULTADOS-DE-ANALISIS.md). jighub no ejecuta ninguna prueba. El informe es entrada hostil: se lee
// con internal/junit (sin entidades propias ni externas, con topes) y el texto y las rutas pasan por las reglas de
// internal/analysis.
//
// Ninguna función decide permisos: enviar es `project.checks` y ver, `project.land`. Lo comprueba quien llama.
package testresults

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/analysis"
	"jighub/internal/junit"
)

// Topes de un envío.
const (
	MaxRaw     = analysis.MaxRaw // descomprimido
	MaxCases   = 20_000          // pruebas que se guardan de un envío; primero las que no pasaron
	maxName    = 300
	maxMessage = 1000
	maxDetail  = 4000
	rowBytes   = 150 // lo que se cuenta por fila además de sus textos
)

var (
	ErrTooBig = errors.New(fmt.Sprintf("el informe de pruebas pasa de %d MiB sin comprimir: repártelo y usa una categoría por parte", MaxRaw>>20)) // idioma: no: API
	ErrFormat = errors.New("no es un informe JUnit con al menos una prueba (XML con <testsuites> o <testsuite>, sin entidades propias)")           // idioma: no: API
)

// Case es una prueba tal como se guarda.
type Case struct {
	N       int    `json:"n"`
	Key     string `json:"key"`
	Suite   string `json:"suite"`
	Class   string `json:"class"`
	Name    string `json:"name"`
	Status  int16  `json:"status"`
	Millis  int64  `json:"duration_ms"`
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
}

// Parsed es un informe leído.
type Parsed struct {
	Cases                  []Case // como mucho MaxCases
	Tests, Failed, Skipped int    // del informe entero; Failed incluye los errores
	Millis                 int64
	Omitted                int
}

// Estados, como se escriben fuera.
var statusNames = [...]string{"failed", "error", "flaky", "skipped", "passed"}

// StatusName es la palabra de un estado: failed, error, flaky, skipped o passed.
func StatusName(status int16) string {
	if status < 0 || int(status) >= len(statusNames) {
		return "passed"
	}
	return statusNames[status]
}

// fileLine es «carpeta/archivo.ext:12» dentro de la salida de un fallo. Pide una carpeta: un nombre suelto no dice cuál es.
var fileLine = regexp.MustCompile(`((?:[\w.@+-]*/)+[\w.@+-]+\.[A-Za-z][A-Za-z0-9]{0,9}):([0-9]{1,7})`)

// Where es el archivo y la línea de una prueba: lo que dice el informe en file y line o, si no, la primera ruta del proyecto
// con línea que aparezca en la salida del fallo. strip es el principio de las rutas que sobra.
func Where(file string, line int, text, strip string) (string, int) {
	if p := analysis.CleanPath(file, strip); p != "" {
		if line < 0 || line > analysis.MaxLine {
			line = 0
		}
		return p, line
	}
	for _, m := range fileLine.FindAllStringSubmatch(text, 8) {
		if p := analysis.CleanPath(m[1], strip); p != "" {
			n, _ := strconv.Atoi(m[2])
			if n > 0 && n <= analysis.MaxLine {
				return p, n
			}
		}
	}
	return "", 0
}

func key(suite, class, name string) string {
	sum := sha256.Sum256([]byte(suite + "\x00" + class + "\x00" + name))
	return hex.EncodeToString(sum[:16])
}

// Parse lee un informe JUnit. strip es el principio de las rutas que sobra (la carpeta del runner).
func Parse(r io.Reader, strip string) (Parsed, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxRaw+1))
	if err != nil {
		return Parsed{}, ErrFormat
	}
	if len(data) > MaxRaw {
		return Parsed{}, ErrTooBig
	}
	var out Parsed
	var bad, rest []Case
	// De las que pasaron se quedan las más lentas: al juntar el doble de las que caben se ordenan y se sueltan las rápidas.
	slower := func(a, b Case) int { return int(min(max(b.Millis-a.Millis, -1), 1)) }
	full, floor := false, int64(0) // con full, una que no tarde más que floor ya no entra
	_, ok := junit.ParseAll(data, func(c junit.Case) {
		out.Tests++
		out.Millis += c.Millis
		status := int16(c.Status)
		switch c.Status {
		case junit.Failed, junit.Errored:
			out.Failed++
		case junit.Skipped:
			out.Skipped++
		}
		list := &rest
		if c.Status <= junit.Flaky {
			list = &bad
			if len(bad) >= MaxCases {
				return
			}
		} else if full && c.Millis <= floor {
			return
		}
		x := Case{Suite: analysis.CleanText(c.Suite, maxName, false), Class: analysis.CleanText(c.Class, maxName, false),
			Name: analysis.CleanText(c.Name, maxName, false), Status: status, Millis: c.Millis}
		x.Key = key(x.Suite, x.Class, x.Name)
		if c.Status <= junit.Flaky { // de lo que pasó no se guarda ni mensaje ni salida
			x.Message = analysis.CleanText(c.Message, maxMessage, false)
			x.Detail = analysis.CleanText(c.Detail, maxDetail, true)
			if x.Message == "" {
				first, _, _ := strings.Cut(x.Detail, "\n")
				x.Message = analysis.CleanText(first, maxMessage, false)
			}
		}
		x.Path, x.Line = Where(c.File, c.Line, c.Detail+"\n"+c.Message, strip)
		*list = append(*list, x)
		if len(rest) >= 2*MaxCases {
			slices.SortStableFunc(rest, slower)
			rest = rest[:MaxCases]
			full, floor = true, rest[MaxCases-1].Millis
		}
	})
	if !ok {
		return Parsed{}, ErrFormat
	}
	// Si no caben todas, se quedan las que no pasaron y, del resto, las más lentas.
	if len(bad)+len(rest) > MaxCases {
		slices.SortStableFunc(rest, slower)
		rest = rest[:min(len(rest), MaxCases-len(bad))]
	}
	out.Cases = append(bad, rest...)
	for i := range out.Cases {
		out.Cases[i].N = i
	}
	out.Omitted = out.Tests - len(out.Cases)
	return out, nil
}

// size es lo que ocupa lo guardado, para los topes del proyecto.
func (p Parsed) size() int64 {
	n := int64(rowBytes)
	for _, c := range p.Cases {
		n += rowBytes + int64(len(c.Suite)+len(c.Class)+len(c.Name)+len(c.Path)+len(c.Message)+len(c.Detail))
	}
	return n
}
