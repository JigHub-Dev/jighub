// Package junit lee un informe de pruebas en el XML «JUnit», que escriben casi todas las herramientas de pruebas. El archivo
// lo escribe cualquiera: se lee por piezas, sin recursión y con topes, y las entidades que declare no se expanden.
package junit

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"strconv"
	"strings"

	"jighub/internal/ajeno"
)

const (
	maxCases    = 100
	maxMessage  = 500  // runas del mensaje de un fallo
	maxDetail   = 4000 // runas de su salida
	maxNameLen  = 300
	maxElements = 200_000
	maxDepth    = 64
	// maxAll son las piezas que se leen al recibir un informe entero (ParseAll): unas 300.000 pruebas.
	maxAll  = 2_000_000
	maxFile = 1000 // runas de la ruta que dice el informe
)

// Status es cómo salió una prueba, de lo peor a lo mejor.
type Status uint8

const (
	Failed Status = iota
	Errored
	// Flaky: falló y al repetirla pasó (flakyFailure y flakyError de Maven).
	Flaky
	Skipped
	Passed
)

// Report es el resumen de un informe.
type Report struct {
	Tests, Failed, Errored, Skipped int
	Bad                             []Case // las que fallaron o dieron error, en orden
	Cut                             bool   // hay más fallos de los que salen
}

// Case es una prueba. En Report.Bad solo salen las que no pasaron.
type Case struct {
	Suite, Class, Name, Message, Detail string
	Error                               bool // dio error en lugar de fallar
	Status                              Status
	Millis                              int64  // lo que tardó, según el informe
	File                                string // tal como lo escribe el informe: sin comprobar
	Line                                int
}

// Passed son las que pasaron.
func (r Report) Passed() int { return max(r.Tests-r.Failed-r.Errored-r.Skipped, 0) }

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	i := 0
	for j := range s {
		if i == n {
			return s[:j] + "…"
		}
		i++
	}
	return s
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// millis lee un «time» en segundos; lo que no sea un número razonable es 0.
func millis(s string) int64 {
	v, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 64)
	if err != nil || !(v > 0) || v > 30*24*3600 {
		return 0
	}
	return int64(v*1000 + 0.5)
}

// ParseAll lee data y entrega cada prueba a each, también las que pasan. false si no es un informe JUnit con al menos una.
func ParseAll(data []byte, each func(Case)) (Report, bool) {
	type leido struct {
		informe Report
		casos   []Case
		ok      bool
	}
	// each corre aquí y no dentro del análisis: si el plazo vence, el que sigue corriendo no toca nada de quien llama.
	r, err := ajeno.Analizar(context.Background(), "junit", len(data), ajeno.Tope, ajeno.Plazo, func() (leido, error) {
		var out leido
		out.informe, out.ok = parseHere(data, maxAll, func(c Case) { out.casos = append(out.casos, c) })
		return out, nil
	})
	if err != nil || !r.ok {
		return Report{}, false
	}
	for _, c := range r.casos {
		each(c)
	}
	return r.informe, true
}

// Parse lee data. false si no es un informe JUnit con al menos una prueba.
func Parse(data []byte) (Report, bool) {
	type leido struct {
		informe Report
		ok      bool
	}
	r, err := ajeno.Analizar(context.Background(), "junit", len(data), ajeno.Tope, ajeno.Plazo, func() (leido, error) {
		informe, ok := parseHere(data, maxElements, nil)
		return leido{informe, ok}, nil
	})
	return r.informe, err == nil && r.ok
}

func parseHere(data []byte, elements int, each func(Case)) (Report, bool) {
	var r Report
	d := xml.NewDecoder(bytes.NewReader(data))
	var suites []string
	var cur *Case
	var text strings.Builder
	var failed, errored, skipped, flaky, inFault bool
	root, depth := false, 0
	for range elements {
		tok, err := d.Token()
		if err == io.EOF {
			return r, r.Tests > 0
		}
		if err != nil {
			return Report{}, false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth++; depth > maxDepth {
				return Report{}, false
			}
			if !root {
				if t.Name.Local != "testsuites" && t.Name.Local != "testsuite" {
					return Report{}, false
				}
				root = true
			}
			switch t.Name.Local {
			case "testsuite":
				suites = append(suites, clip(attr(t, "name"), maxNameLen))
			case "testcase":
				cur = &Case{Class: clip(attr(t, "classname"), maxNameLen), Name: clip(attr(t, "name"), maxNameLen),
					Millis: millis(attr(t, "time")), File: clip(attr(t, "file"), maxFile)}
				cur.Line, _ = strconv.Atoi(attr(t, "line"))
				if len(suites) > 0 {
					cur.Suite = suites[len(suites)-1]
				}
				failed, errored, skipped, flaky = false, false, false, false
			case "failure", "error", "flakyFailure", "flakyError":
				if cur != nil {
					failed = failed || t.Name.Local == "failure"
					errored = errored || t.Name.Local == "error"
					flaky = flaky || strings.HasPrefix(t.Name.Local, "flaky")
					cur.Message = clip(attr(t, "message"), maxMessage)
					inFault = true
					text.Reset()
				}
			case "skipped":
				skipped = cur != nil
			}
		case xml.CharData:
			if inFault && text.Len() < 4*maxDetail {
				text.Write(t[:min(len(t), 4*maxDetail-text.Len())])
			}
		case xml.EndElement:
			depth--
			switch t.Name.Local {
			case "testsuite":
				if len(suites) > 0 {
					suites = suites[:len(suites)-1]
				}
			case "failure", "error", "flakyFailure", "flakyError":
				if inFault {
					cur.Detail = clip(strings.ToValidUTF8(text.String(), ""), maxDetail)
					inFault = false
				}
			case "testcase":
				if cur == nil {
					continue
				}
				r.Tests++
				switch {
				case errored && !failed:
					r.Errored++
					cur.Error, cur.Status = true, Errored
				case failed:
					r.Failed++
					cur.Status = Failed
				case skipped:
					r.Skipped++
					cur.Status = Skipped
				case flaky:
					cur.Status = Flaky
				default:
					cur.Status = Passed
				}
				if each != nil {
					each(*cur)
				}
				if failed || errored {
					if len(r.Bad) < maxCases {
						r.Bad = append(r.Bad, *cur)
					} else {
						r.Cut = true
					}
				}
				cur, inFault = nil, false
			}
		}
	}
	return Report{}, false
}
