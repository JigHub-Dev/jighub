// Package tabular lee CSV y TSV para la vista de archivo de jighub: detecta el separador, tolera comillas mal cerradas
// y dice qué columnas son numéricas.
package tabular

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Table es el resultado de leer un archivo. Header es la primera fila, completada hasta Cols; Rows, el resto, cada una con
// las celdas que trae (puede tener menos de Cols).
type Table struct {
	Sep     rune
	Header  []string
	Rows    [][]string
	Cols    int
	Numeric []bool // por columna: casi todas sus celdas son números
	Lenient bool   // hubo comillas mal cerradas y se leyó de forma tolerante
}

// ErrFormat es un archivo que no se puede leer como tabla.
var ErrFormat = idioma.NuevoError(textos.ProyectoBaseBNoEsTabla)

var candidates = []rune{',', ';', '\t', '|'}

// maxCellLines es el tope de saltos de línea dentro de una celda: más que eso es casi seguro una comilla sin cerrar.
const maxCellLines = 200

// DetectSeparator elige el separador que da un número de columnas parejo (y mayor que uno) en las primeras filas.
// Con empate gana el orden `,` `;` tab `|`. Si ninguno parte el texto, devuelve la coma.
func DetectSeparator(data []byte) (sep rune) {
	defer ajeno.Red("tabular.separador", func(error) { sep = ',' })
	return detectSeparatorHere(data)
}

func detectSeparatorHere(data []byte) rune {
	data = trimBOM(data)
	sample := data
	if len(sample) > 64<<10 {
		sample = sample[:64<<10]
		if i := bytes.LastIndexByte(sample, '\n'); i > 0 {
			sample = sample[:i]
		}
	}
	best, bestScore := ',', 0
	for _, c := range candidates {
		r := csv.NewReader(bytes.NewReader(sample))
		r.Comma = c
		r.LazyQuotes = true
		r.FieldsPerRecord = -1
		counts := map[int]int{}
		n := 0
		for n < 30 {
			rec, err := r.Read()
			if err != nil {
				break
			}
			n++
			counts[len(rec)]++
		}
		modal, modalN := 0, 0
		for k, v := range counts {
			if v > modalN || (v == modalN && k > modal) {
				modal, modalN = k, v
			}
		}
		if modal < 2 {
			continue
		}
		// puntaje: filas con el ancho más común, ponderado por el ancho (más columnas = más seguro que partió bien)
		score := modalN*1000 + modal
		if modalN < n/2 {
			score = modalN
		}
		if score > bestScore {
			best, bestScore = c, score
		}
	}
	return best
}

func trimBOM(b []byte) []byte { return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) }

// Topes de una tabla: la vista completa cada fila hasta el ancho de la más ancha, así que una fila de medio millón de comas
// seguida de medio millón de filas cortas pedía cientos de GB de memoria. Aquí no se rellena: solo lo que se pinta.
const (
	maxCols  = 1000
	maxCells = 1_000_000
)

var (
	errTooBig = idioma.NuevoError(textos.ProyectoBaseBTablaGrande)
	errEmpty  = idioma.NuevoError(textos.ProyectoBaseBArchivoVacio)
	errQuote  = idioma.NuevoError(textos.ProyectoBaseBComilla)
)

// Parse lee todo el archivo. Con sep == 0 lo detecta. Un archivo vacío o con bytes nulos es un error de formato.
func Parse(data []byte, sep rune) (*Table, error) {
	return ajeno.Analizar(context.Background(), "tabular", len(data), ajeno.Tope, ajeno.Plazo, func() (*Table, error) { return parseHere(data, sep) })
}

func parseHere(data []byte, sep rune) (*Table, error) {
	data = trimBOM(data)
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errEmpty
	}
	if bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 || !utf8.Valid(data) {
		return nil, ErrFormat
	}
	if sep == 0 {
		sep = DetectSeparator(data)
	}
	recs, err := read(data, sep, false)
	lenient := false
	if err != nil && !errors.Is(err, errTooBig) {
		recs, err = read(data, sep, true)
		lenient = true
	}
	if errors.Is(err, errTooBig) {
		return nil, err
	}
	if err != nil {
		return nil, ErrFormat
	}
	for _, rec := range recs {
		for _, c := range rec {
			if strings.Count(c, "\n") > maxCellLines {
				return nil, errQuote
			}
		}
	}
	if len(recs) == 0 {
		return nil, errEmpty
	}
	t := &Table{Sep: sep, Lenient: lenient}
	for _, rec := range recs {
		t.Cols = max(t.Cols, len(rec))
	}
	if t.Cols > maxCols || t.Cols*len(recs) > maxCells {
		return nil, errTooBig
	}
	for len(recs[0]) < t.Cols {
		recs[0] = append(recs[0], "")
	}
	t.Header, t.Rows = recs[0], recs[1:]
	t.Numeric = numericColumns(t)
	return t, nil
}

func read(data []byte, sep rune, lazy bool) ([][]string, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	r.LazyQuotes = lazy
	r.FieldsPerRecord = -1
	var out [][]string
	fields := 0
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if fields += len(rec); len(rec) > maxCols || fields > maxCells {
			return nil, errTooBig
		}
		out = append(out, rec)
	}
}

// numericColumns marca las columnas donde al menos el 90 % de las celdas no vacías son números.
func numericColumns(t *Table) []bool {
	out := make([]bool, t.Cols)
	for c := 0; c < t.Cols; c++ {
		nums, total := 0, 0
		for _, row := range t.Rows {
			if c >= len(row) {
				continue
			}
			v := strings.TrimSpace(row[c])
			if v == "" {
				continue
			}
			total++
			if IsNumber(v) {
				nums++
			}
		}
		out[c] = total > 0 && nums*10 >= total*9
	}
	return out
}

// IsNumber dice si el texto es un número (entero, decimal o científico, con signo). No acepta separadores de miles ni NaN/Inf.
func IsNumber(s string) bool {
	if s == "" {
		return false
	}
	if c := s[len(s)-1]; c < '0' || c > '9' {
		if c != '%' {
			return false
		}
		s = s[:len(s)-1]
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E') {
			return false
		}
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// SepName es el nombre del separador para decírselo a quien lee.
func SepName(sep rune) string { return SepText(sep).En(idioma.ES) }

// SepText es SepName en los dos idiomas.
func SepText(sep rune) idioma.Texto {
	switch sep {
	case '\t':
		return textos.ProyectoBaseBTabulador
	case ';':
		return textos.ProyectoBaseBPuntoYComa
	case '|':
		return textos.ProyectoBaseBBarra
	}
	return textos.ProyectoBaseBComa
}
