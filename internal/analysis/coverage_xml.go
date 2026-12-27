package analysis

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"

	"jighub/internal/ajeno"
)

// Cobertura XML (coverage.py, coverlet, gcovr…), JaCoCo XML (Java, Kotlin) y Clover XML (PHPUnit, Istanbul).
//
// El XML es entrada hostil. encoding/xml no lee ninguna DTD ni sale a la red, y en modo estricto rechaza toda entidad que no sea
// una de las cinco de XML: un DOCTYPE que solo nombra su DTD (lo escriben las dos herramientas) se pasa por alto, y uno con
// definiciones dentro se rechaza. Se lee en flujo, con topes de tamaño (limited), de largo de cada pieza, de anidado, de
// archivos y de líneas. Las rutas del informe no se guardan: Match las casa con los archivos del @N (coverage_match.go).

// Formatos XML de cobertura.
const (
	FormatCobertura = "cobertura"
	FormatJaCoCo    = "jacoco"
	FormatClover    = "clover"
)

const (
	maxXMLDepth = 64
	maxXMLToken = 64 << 10  // bytes de una etiqueta (con sus atributos), un texto o un comentario
	maxLineTags = 1_000_000 // elementos <line> por informe
	maxSources  = 10        // elementos <source> distintos que se miran
	maxGroup    = 200       // bytes de un <group> de JaCoCo que se usa para distinguir módulos
)

// groupSep separa el módulo (<group>) del nombre en un informe JaCoCo agregado. El XML no admite ese carácter.
const groupSep = "\x00"

var errDTD = "el XML no puede traer definiciones propias (DTD o entidades)" // idioma: no

// XMLReport es un informe XML leído, con los archivos nombrados como los escribe quien lo generó.
type XMLReport struct {
	format  string
	sources []string
	p       *coverParser
}

// XMLFormat dice si ese formato es de los que hay que casar con el árbol.
func XMLFormat(format string) bool {
	return format == FormatCobertura || format == FormatJaCoCo || format == FormatClover
}

// tokenReader corta una pieza de XML demasiado larga antes de que el decodificador la junte. Es un io.ByteReader para que el
// decodificador no lea por delante y la cuenta valga.
type tokenReader struct {
	r *bufio.Reader
	n int
}

func (t *tokenReader) ReadByte() (byte, error) {
	b, err := t.r.ReadByte()
	if err != nil {
		return 0, err
	}
	if t.n++; t.n > maxXMLToken {
		return 0, ErrTooBig
	}
	return b, nil
}

func (t *tokenReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b, err := t.ReadByte()
	if err != nil {
		return 0, err
	}
	p[0] = b
	return 1, nil
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name && a.Name.Space == "" {
			return a.Value
		}
	}
	return ""
}

// raw devuelve donde se acumula el archivo con ese nombre del informe, o nil si no cabe.
func (p *coverParser) raw(name string) *acc {
	if a := p.files[name]; a != nil {
		return a
	}
	if name == "" || len(name) > MaxPath || len(p.files) >= MaxFiles {
		if len(p.bad) < MaxFiles {
			p.bad[clip(name, MaxPath, false)] = true
		}
		return nil
	}
	a := &acc{}
	p.files[name] = a
	return a
}

// ParseXML lee un informe Cobertura, JaCoCo o Clover.
func ParseXML(r io.Reader, format string) (out *XMLReport, err error) {
	defer ajeno.Red("cobertura", func(error) { out, err = nil, badReport("no se pudo analizar el informe") }) // idioma: no
	return parseXMLHere(r, format)
}

func parseXMLHere(r io.Reader, format string) (*XMLReport, error) {
	if !XMLFormat(format) {
		return nil, badReport("formato de cobertura desconocido: usa go, lcov, cobertura, jacoco o clover") // idioma: no
	}
	jacoco := format == FormatJaCoCo
	clover := format == FormatClover // raíz <coverage>, como Cobertura, pero con <file> y <line num>
	root := "coverage"
	if jacoco {
		root = "report"
	}
	x := &XMLReport{format: format, p: &coverParser{files: map[string]*acc{}, bad: map[string]bool{}}}
	in := &tokenReader{r: bufio.NewReader(&limited{r: r})}
	d := xml.NewDecoder(in)
	d.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		if strings.EqualFold(charset, "us-ascii") || strings.EqualFold(charset, "ascii") {
			return input, nil
		}
		return nil, badReport("el XML tiene que venir en UTF-8") // idioma: no
	}

	var (
		stack   []string
		current *acc
		pkg     string
		groups  []string // los <group> de JaCoCo abiertos, de fuera a dentro
		source  strings.Builder
		seen    = map[string]bool{}
		rooted  bool
		lines   int
	)
	// up es el nombre del n-ésimo elemento abierto contando desde el de dentro (1 es el padre del que empieza).
	up := func(n int) string {
		if n > len(stack) {
			return ""
		}
		return stack[len(stack)-n]
	}
	for {
		in.n = 0
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, readErr(err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			if rooted || !bytes.HasPrefix(t, []byte("DOCTYPE")) || bytes.IndexByte(t, '[') >= 0 {
				return nil, badReport(errDTD)
			}
		case xml.StartElement:
			name := t.Name.Local
			if len(stack) == 0 {
				if rooted || name != root {
					return nil, badReport("el XML no es un informe " + format + ": su raíz es <" + root + ">") // idioma: no
				}
				rooted = true
			}
			if len(stack) >= maxXMLDepth {
				return nil, ErrTooBig
			}
			switch {
			// En Clover, <testproject> (los archivos de pruebas) no se lee.
			case clover && name == "file" && (up(1) == "project" || up(1) == "package" && up(2) == "project"):
				file := attr(t, "path")
				if file == "" {
					file = attr(t, "name")
				}
				current = x.p.raw(file)
			case clover && name == "line":
				if lines++; lines > maxLineTags {
					return nil, ErrTooBig
				}
				kind := attr(t, "type") // las de «method» son la declaración: no cuentan como línea
				if n, err := strconv.Atoi(attr(t, "num")); err == nil && up(1) == "file" && (kind == "stmt" || kind == "cond") {
					hit := positive(attr(t, "count")) || positive(attr(t, "truecount")) || positive(attr(t, "falsecount"))
					if err := x.p.mark(current, n, n, hit); err != nil {
						return nil, err
					}
				}
			case !jacoco && !clover && name == "source" && up(1) == "sources":
				source.Reset()
			case !jacoco && !clover && name == "class":
				current = x.p.raw(attr(t, "filename"))
			case jacoco && name == "group":
				groups = append(groups, attr(t, "name"))
			case jacoco && name == "package":
				pkg = attr(t, "name")
			case jacoco && name == "sourcefile" && up(1) == "package":
				file := attr(t, "name")
				if file == "" || strings.ContainsAny(file, "/\\") {
					current = x.p.raw("")
					break
				}
				if pkg != "" {
					file = pkg + "/" + file
				}
				// Dos módulos pueden traer el mismo paquete y archivo: no se juntan antes de casar.
				if n := len(groups); n > 0 {
					if g := groups[n-1]; g != "" && g != "." && g != ".." && len(g) <= maxGroup && len(g)+len(file) < MaxPath && !strings.ContainsAny(g, "/\\") {
						file = g + groupSep + file
					}
				}
				current = x.p.raw(file)
			case name == "line":
				if lines++; lines > maxLineTags {
					return nil, ErrTooBig
				}
				// En Cobertura solo las líneas de la clase: las de <methods> son las mismas.
				var number, hits string
				if jacoco && up(1) == "sourcefile" {
					number, hits = attr(t, "nr"), attr(t, "ci")
					if !positive(hits) && !positive(attr(t, "mi")) {
						number = ""
					}
				} else if !jacoco && up(1) == "lines" && up(2) == "class" {
					number, hits = attr(t, "number"), attr(t, "hits")
				}
				if n, err := strconv.Atoi(number); err == nil {
					if err := x.p.mark(current, n, n, positive(hits)); err != nil {
						return nil, err
					}
				}
			}
			stack = append(stack, name)
		case xml.CharData:
			if !jacoco && up(1) == "source" && up(2) == "sources" && source.Len() <= MaxPath {
				source.Write(t)
			}
		case xml.EndElement:
			name := up(1)
			stack = stack[:len(stack)-1]
			switch {
			case !jacoco && name == "source" && up(1) == "sources":
				s := strings.TrimSpace(source.String())
				if s != "" && len(s) <= MaxPath && !seen[s] && len(x.sources) < maxSources {
					seen[s] = true
					x.sources = append(x.sources, s)
				}
			case !jacoco && !clover && name == "class", jacoco && name == "sourcefile", clover && name == "file":
				current = nil
			case jacoco && name == "package":
				pkg = ""
			case jacoco && name == "group" && len(groups) > 0:
				groups = groups[:len(groups)-1]
			}
		}
	}
	if !rooted || len(x.p.files)+len(x.p.bad) == 0 {
		return nil, badReport("el informe no trae ningún archivo en ese formato") // idioma: no
	}
	return x, nil
}
