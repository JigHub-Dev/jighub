// Package debajo dice qué cambió por debajo de quien trabaja sobre un @N: lee las rutas y los tramos de líneas que vigila,
// y sigue esos tramos cambio a cambio para saber si alguno los tocó y dónde han quedado. No habla con jig ni con la base: le
// dan el diff de cada archivo.
package debajo

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Range son unas líneas de un archivo, desde 1 y con las dos incluidas. To = From-1 es un hueco: lo que había se borró.
type Range struct{ From, To int }

// Level es cuánto se acercó un cambio a un tramo.
type Level int

const (
	// Apart: tocó el archivo lejos del tramo.
	Apart Level = iota
	// Near: cambió la línea pegada por arriba o por abajo, que al unir suele chocar igual.
	Near
	// Same: cambió alguna línea del tramo o metió líneas dentro.
	Same
)

const (
	maxRanges = 20
	maxLine   = 10_000_000
)

var errRanges = errors.New("los tramos son como 10-40 o 10-40,55: desde 1, hasta 20 tramos") // idioma: no

// SplitSpec parte «ruta:10-40,55» en la ruta y sus tramos. Sin un final así, todo es la ruta.
func SplitSpec(spec string) (path string, ranges []Range, err error) {
	i := strings.LastIndexByte(spec, ':')
	if i < 0 || i == len(spec)-1 || strings.Trim(spec[i+1:], "0123456789-,") != "" {
		return spec, nil, nil
	}
	parts := strings.Split(spec[i+1:], ",")
	if len(parts) > maxRanges {
		return "", nil, errRanges
	}
	for _, part := range parts {
		a, b, two := strings.Cut(part, "-")
		from, err := strconv.Atoi(a)
		to := from
		if err == nil && two {
			to, err = strconv.Atoi(b)
		}
		if err != nil || from < 1 || to < from || to > maxLine {
			return "", nil, errRanges
		}
		ranges = append(ranges, Range{From: from, To: to})
	}
	return spec[:i], ranges, nil
}

// Format escribe los tramos como se piden: «12-42,60».
func Format(rs []Range) string {
	var out []string
	for _, r := range rs {
		switch {
		case r.To > r.From:
			out = append(out, strconv.Itoa(r.From)+"-"+strconv.Itoa(r.To))
		default:
			out = append(out, strconv.Itoa(r.From))
		}
	}
	return strings.Join(out, ",")
}

// Edit cambia las Del líneas viejas desde At por Ins nuevas. Con Del 0 se insertan delante de la línea At.
type Edit struct{ At, Del, Ins int }

// Edits saca de un diff unificado lo que cambió, en números de línea de la versión de antes. ok es false si algún tramo no
// trae las líneas que anuncia (un diff recortado): entonces no se sabe qué tocó.
func Edits(diff string) (edits []Edit, ok bool) {
	var at, oldLeft, newLeft int
	var cur Edit
	flush := func() {
		if cur.Del > 0 || cur.Ins > 0 {
			edits = append(edits, cur)
		}
		cur = Edit{}
	}
	seen := false
	for _, line := range strings.Split(strings.TrimSuffix(diff, "\n"), "\n") {
		if oldLeft == 0 && newLeft == 0 {
			flush()
			if !strings.HasPrefix(line, "@@ -") {
				if seen && !strings.HasPrefix(line, `\`) {
					return nil, false
				}
				continue // cabeceras antes del primer tramo
			}
			f := strings.Fields(line)
			if len(f) < 3 || !strings.HasPrefix(f[2], "+") {
				return nil, false
			}
			var good1, good2 bool
			at, oldLeft, good1 = span(f[1][1:])
			_, newLeft, good2 = span(f[2][1:])
			if !good1 || !good2 {
				return nil, false
			}
			if oldLeft == 0 {
				at++ // «-a,0» es «después de la línea a»
			}
			seen = true
			continue
		}
		kind := byte(' ') // una línea de contexto vacía puede venir sin su espacio
		if line != "" {
			kind = line[0]
		}
		switch kind {
		case ' ':
			flush()
			at, oldLeft, newLeft = at+1, oldLeft-1, newLeft-1
		case '-':
			if cur.Del == 0 && cur.Ins == 0 {
				cur.At = at
			}
			cur.Del, at, oldLeft = cur.Del+1, at+1, oldLeft-1
		case '+':
			if cur.Del == 0 && cur.Ins == 0 {
				cur.At = at
			}
			cur.Ins, newLeft = cur.Ins+1, newLeft-1
		case '\\':
		default:
			return nil, false
		}
		if oldLeft < 0 || newLeft < 0 {
			return nil, false
		}
	}
	if oldLeft != 0 || newLeft != 0 || !seen {
		return nil, false
	}
	flush()
	return edits, true
}

// span lee «a» o «a,n» de la cabecera de un tramo.
func span(s string) (start, n int, ok bool) {
	a, b, two := strings.Cut(s, ",")
	start, err := strconv.Atoi(a)
	n = 1
	if err == nil && two {
		n, err = strconv.Atoi(b)
	}
	return start, n, err == nil && start >= 0 && n >= 0 && start <= maxLine && n <= maxLine
}

// Follow pasa los tramos por un cambio: cuánto se acercó y dónde quedan en la versión nueva. edits van en orden y sin pisarse,
// como los da Edits.
func Follow(rs []Range, edits []Edit) (Level, []Range) {
	level := Apart
	out := slices.Clone(rs)
	for i, r := range rs {
		from, to := r.From, r.To
		for _, e := range edits {
			end := e.At + e.Del // la primera línea vieja que no cambia
			switch {
			case e.Del > 0 && e.At <= r.To && end > r.From, e.Del == 0 && r.From < e.At && e.At <= r.To:
				level = Same
				from, to = min(from, e.At), max(to, end-1)
			case e.At <= r.To+1 && end >= r.From:
				level = max(level, Near)
			}
		}
		newFrom, newTo := from, to
		for _, e := range edits {
			if e.At+e.Del <= from {
				newFrom += e.Ins - e.Del
			}
			if e.At <= to {
				newTo += e.Ins - e.Del
			}
		}
		out[i] = Range{From: newFrom, To: max(newTo, newFrom-1)}
	}
	return level, out
}
