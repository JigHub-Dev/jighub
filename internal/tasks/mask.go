package tasks

import (
	"bytes"
	"encoding/base64"
	"sort"
	"strings"
)

// El tapado de secretos en registros y archivos. Es una red, no una barrera: quien puede entrar código que la tarea ejecuta
// puede transformar un secreto y sacarlo.

const (
	masked       = "***"
	minMaskLine  = 6  // una línea de un secreto de varias más corta que esto («{», «  },») taparía medio registro
	base64Column = 76 // donde parte sus líneas la orden `base64`
)

// Masker tapa los valores de unos secretos. El nulo y el vacío no tapan nada.
type Masker struct {
	patterns [][]byte // lo que se cambia por *** en el texto
	literals [][]byte // los valores tal cual, para mirar archivos
}

// NewMasker prepara el tapado de esos valores: literal, línea a línea y en base64.
func NewMasker(secrets map[string]string) *Masker {
	m := &Masker{}
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			m.patterns = append(m.patterns, []byte(s))
		}
	}
	encodings := []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding}
	var values []string
	for _, v := range secrets {
		values = append(values, v)
		// Una clave pegada con su salto final también se tapa cuando sale sin él (`$(cat …)` lo quita).
		if t := strings.TrimRight(v, "\r\n"); t != v && len(t) >= minMaskLine {
			values = append(values, t)
		}
	}
	for _, v := range values {
		if v == "" {
			continue
		}
		m.literals = append(m.literals, []byte(v))
		if strings.Contains(v, "\n") {
			m.literals = append(m.literals, []byte(strings.ReplaceAll(v, "\n", "\r\n")))
		}
		add(v)
		if strings.Contains(v, "\n") {
			for _, line := range strings.Split(v, "\n") {
				if line = strings.TrimSpace(line); len(line) >= minMaskLine {
					add(line)
				}
			}
		}
		// Con y sin el salto final: `echo "$X" | base64` codifica también el salto.
		for _, plain := range []string{v, v + "\n"} {
			for _, enc := range encodings {
				e := enc.EncodeToString([]byte(plain))
				add(e)
				// La orden `base64` parte en líneas, y lo hace con la codificación estándar.
				for enc == base64.StdEncoding && len(e) > base64Column {
					add(e[:base64Column])
					e = e[base64Column:]
					if len(e) >= minMaskLine && len(e) <= base64Column {
						add(e)
					}
				}
			}
		}
	}
	return m
}

// Mask devuelve data con cada aparición cambiada por ***. data son líneas enteras. Las apariciones que se solapan se tapan
// juntas, para que no quede a la vista el resto de una.
func (m *Masker) Mask(data []byte) []byte {
	if m == nil {
		return data
	}
	var spans [][2]int
	for _, p := range m.patterns {
		for off := 0; off < len(data); {
			i := bytes.Index(data[off:], p)
			if i < 0 {
				break
			}
			spans = append(spans, [2]int{off + i, off + i + len(p)})
			off += i + 1
		}
	}
	if len(spans) == 0 {
		return data
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	out := make([]byte, 0, len(data))
	done, start, end := 0, spans[0][0], spans[0][1]
	flush := func() {
		out = append(append(out, data[done:start]...), masked...)
		done = end
	}
	for _, s := range spans[1:] {
		if s[0] < end {
			end = max(end, s[1])
			continue
		}
		flush()
		start, end = s[0], s[1]
	}
	flush()
	return append(out, data[done:]...)
}

// MaskString es Mask sobre un texto.
func (m *Masker) MaskString(s string) string { return string(m.Mask([]byte(s))) }

// Contains dice si data lleva algún valor tal cual.
func (m *Masker) Contains(data []byte) bool {
	if m == nil {
		return false
	}
	for _, l := range m.literals {
		if bytes.Contains(data, l) {
			return true
		}
	}
	return false
}
