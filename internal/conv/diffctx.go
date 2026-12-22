package conv

import (
	"fmt"
	"strings"
)

// MaxRangeLines es cuántas líneas abarca como mucho un comentario sobre un rango.
const MaxRangeLines = 200

// rangeError es un rango que no vale: cuenta como ErrBadAnchor y dice por qué.
type rangeError string

func (e rangeError) Error() string { return string(e) }
func (e rangeError) Unwrap() error { return ErrBadAnchor }

var (
	// ErrBadRange: las líneas pedidas no van seguidas en el diff, de un solo lado y en un mismo bloque.
	ErrBadRange error = rangeError("el rango tiene que ser de líneas seguidas del diff, del mismo lado y del mismo bloque")
	// ErrRangeTooLong: el rango pasa de MaxRangeLines.
	ErrRangeTooLong error = rangeError(fmt.Sprintf("un comentario abarca %d líneas como máximo: elige un rango más corto", MaxRangeLines))
)

// RangeStart comprueba el inicio pedido de un rango que acaba en line. Devuelve 0 si es una sola línea (start sin poner o
// igual a line).
func RangeStart(start, line int) (int, error) {
	switch {
	case start == 0 || start == line:
		return 0, nil
	case start < 1 || start > line:
		return 0, ErrBadRange
	case line-start >= MaxRangeLines:
		return 0, ErrRangeTooLong
	}
	return start, nil
}

// ContextFromDiff es RangeFromDiff para una sola línea.
func ContextFromDiff(diff, side string, line, before int) ([]CtxLine, bool) {
	out, err := RangeFromDiff(diff, side, 0, line, before)
	return out, err == nil
}

// RangeFromDiff busca en el diff unificado de un archivo (el texto que da jigd) las líneas `start`..`line` del lado `side`
// (start 0: solo `line`) y devuelve hasta `before` filas anteriores más las del rango, que van marcadas. Sirve para que un
// comentario por línea guarde lo que se veía cuando se escribió, y para comprobar que las líneas existen en el diff, seguidas
// y en un mismo bloque. De lo que hay dentro del rango solo se guardan las filas de su lado.
func RangeFromDiff(diff, side string, start, line, before int) ([]CtxLine, error) {
	start, err := RangeStart(start, line)
	if err != nil {
		return nil, err
	}
	first := line
	if start > 0 {
		first = start
	}
	rows := diffRows(diff)
	from, found := -1, 0
	var sel []CtxLine
	for i, r := range rows {
		n, ok := onSide(r, side)
		if !ok || n < first || n > line {
			continue
		}
		if n == first {
			from = i
		}
		r.Sel = true
		sel = append(sel, r)
		if n == line {
			found = line - first + 1
			break
		}
	}
	switch {
	case found == 0:
		return nil, ErrBadAnchor
	case from < 0 || len(sel) != found: // falta alguna: el rango salta de un bloque a otro
		return nil, ErrBadRange
	}
	out := append([]CtxLine(nil), rows[max(0, from-before):from]...)
	out = append(out, sel...)
	for k := range out {
		out[k].Text = clipCtx(out[k].Text)
	}
	return out, nil
}

// Relocate busca en el diff de otra versión la línea de un comentario: la del mismo número si ella y las guardadas justo antes
// dicen lo mismo y, si no, la única del archivo que lo cumpla. En un rango las guardadas incluyen el rango entero, así que
// o se sitúa completo o no se sitúa; devuelve su última línea.
func Relocate(diff string, a *CommentAnchor) (int, bool) {
	var want []string // la línea comentada y las seguidas de antes, hacia atrás
	for i, next := len(a.Ctx)-1, a.Line; i >= 0; i-- {
		if n, ok := onSide(a.Ctx[i], a.Side); ok {
			if n != next {
				break
			}
			want, next = append(want, a.Ctx[i].Text), next-1
		}
	}
	if len(want) == 0 {
		return 0, false
	}
	text := map[int]string{}
	var lines []int
	for _, r := range diffRows(diff) {
		if n, ok := onSide(r, a.Side); ok {
			text[n] = clipCtx(r.Text)
			lines = append(lines, n)
		}
	}
	same := func(at int) bool {
		for k, w := range want {
			if t, ok := text[at-k]; !ok || t != w {
				return false
			}
		}
		return true
	}
	if same(a.Line) {
		return a.Line, true
	}
	found, hits := 0, 0
	for _, n := range lines {
		if same(n) {
			found, hits = n, hits+1
		}
	}
	return found, hits == 1
}

// onSide es el número de la fila en ese lado, si está en él.
func onSide(r CtxLine, side string) (int, bool) {
	switch side {
	case "new":
		return r.New, r.Op != "-"
	case "old":
		return r.Old, r.Op != "+"
	}
	return 0, false
}

func clipCtx(s string) string {
	if len(s) > 400 {
		return s[:400] + "…"
	}
	return s
}

func diffRows(diff string) []CtxLine {
	var rows []CtxLine
	o, n := 0, 0
	in := false
	for _, t := range strings.Split(diff, "\n") {
		if strings.HasPrefix(t, "@@") {
			o, n = parseHunk(t)
			in = true
			continue
		}
		if !in || t == "" {
			continue
		}
		switch t[0] {
		case '+':
			rows = append(rows, CtxLine{Op: "+", New: n, Text: t[1:]})
			n++
		case '-':
			rows = append(rows, CtxLine{Op: "-", Old: o, Text: t[1:]})
			o++
		case '\\':
		default:
			rows = append(rows, CtxLine{Op: " ", Old: o, New: n, Text: strings.TrimPrefix(t, " ")})
			o++
			n++
		}
	}
	return rows
}

// parseHunk lee «@@ -a,b +c,d @@» y devuelve las líneas iniciales de cada lado.
func parseHunk(h string) (old, new int) {
	f := strings.Fields(h)
	if len(f) < 3 {
		return 0, 0
	}
	return num(f[1]), num(f[2])
}

func num(s string) int {
	s = strings.TrimLeft(s, "+-")
	if i := strings.IndexByte(s, ','); i >= 0 {
		s = s[:i]
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
