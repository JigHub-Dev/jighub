// Package difftext numera un diff unificado para leerlo: para comentar una línea hace falta su número en el archivo, y
// sacarlo a mano de las cabeceras «@@» falla.
package difftext

import (
	"fmt"
	"strconv"
	"strings"
)

// Number parte un diff en líneas y pone delante de las de cada bloque su número en el archivo de antes y en el de después.
// Las cabeceras quedan como están. Un diff vacío no da líneas.
func Number(diff string) []string {
	diff = strings.TrimRight(diff, "\r\n")
	if diff == "" {
		return nil
	}
	var oldN, newN, oldLeft, newLeft int
	lines := strings.Split(diff, "\n")
	for i, l := range lines {
		l = strings.TrimSuffix(l, "\r")
		if oldLeft <= 0 && newLeft <= 0 {
			if a, b, c, d, ok := header(l); ok {
				oldN, oldLeft, newN, newLeft = a, b, c, d
			}
			lines[i] = l
			continue
		}
		o, n := "", ""
		switch {
		case strings.HasPrefix(l, `\`): // «No newline at end of file»
			lines[i] = l
			continue
		case strings.HasPrefix(l, "+"):
			n = strconv.Itoa(newN)
			newN, newLeft = newN+1, newLeft-1
		case strings.HasPrefix(l, "-"):
			o = strconv.Itoa(oldN)
			oldN, oldLeft = oldN+1, oldLeft-1
		default:
			o, n = strconv.Itoa(oldN), strconv.Itoa(newN)
			oldN, oldLeft, newN, newLeft = oldN+1, oldLeft-1, newN+1, newLeft-1
		}
		lines[i] = fmt.Sprintf("%4s %4s %s", o, n, l)
	}
	return lines
}

// header lee «@@ -a[,b] +c[,d] @@»: dónde empieza el bloque en cada lado y cuántas líneas tiene.
func header(l string) (oldStart, oldCount, newStart, newCount int, ok bool) {
	rest, found := strings.CutPrefix(l, "@@ -")
	if !found {
		return 0, 0, 0, 0, false
	}
	rest, _, found = strings.Cut(rest, " @@")
	if !found {
		return 0, 0, 0, 0, false
	}
	before, after, found := strings.Cut(rest, " +")
	if !found {
		return 0, 0, 0, 0, false
	}
	side := func(s string) (start, count int, ok bool) {
		a, b, has := strings.Cut(s, ",")
		start, err := strconv.Atoi(a)
		if err != nil {
			return 0, 0, false
		}
		if !has {
			return start, 1, true
		}
		count, err = strconv.Atoi(b)
		return start, count, err == nil
	}
	oldStart, oldCount, ok1 := side(before)
	newStart, newCount, ok2 := side(after)
	return oldStart, oldCount, newStart, newCount, ok1 && ok2
}
