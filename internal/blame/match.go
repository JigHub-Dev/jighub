package blame

// Match es el diff de líneas (Myers) que ya no usa la autoría (jig la calcula) pero sí `internal/udiff` para mostrar cambios entre
// versiones de un texto.

import (
	"context"
	"errors"
)

// maxEdits es el tope de ediciones que explora el diff. Más allá, el tramo del medio se da por reescrito: mantiene la memoria en unos
// MB aunque se compare un texto con otro totalmente distinto.
const maxEdits = 2000

// maxWork acota el trabajo del diff (diagonales visitadas más líneas avanzadas): con muchas líneas repetidas, cada diagonal puede
// recorrer el archivo entero y el tope de ediciones solo no basta.
const maxWork = 30_000_000

// ErrTooCostly dice que comparar los dos textos pasa del tope de trabajo o el contexto terminó antes de acabar.
var ErrTooCostly = errors.New("comparar estos textos cuesta demasiado")

// Match alinea b con a: devuelve, para cada línea de b, el índice de la línea de a con la que coincide o -1 si es nueva.
// Las coincidencias son una subsecuencia común más larga (Myers), con prefijo y sufijo comunes recortados primero. Devuelve
// ErrTooCostly si pasa del tope de trabajo o el contexto termina.
func Match(ctx context.Context, a, b []int32) ([]int, error) {
	out := make([]int, len(b))
	for i := range out {
		out[i] = -1
	}
	lo := 0
	for lo < len(a) && lo < len(b) && a[lo] == b[lo] {
		out[lo] = lo
		lo++
	}
	ea, eb := len(a), len(b)
	for ea > lo && eb > lo && a[ea-1] == b[eb-1] {
		out[eb-1] = ea - 1
		ea--
		eb--
	}
	ma, mb := a[lo:ea], b[lo:eb]
	if len(ma) == 0 || len(mb) == 0 {
		return out, nil
	}
	pairs, err := myers(ctx, ma, mb)
	if err != nil {
		return nil, err
	}
	for _, p := range pairs {
		out[lo+p[1]] = lo + p[0]
	}
	return out, nil
}

// myers devuelve los pares (índice en a, índice en b) de una subsecuencia común más larga, o nada si pasa de maxEdits.
func myers(ctx context.Context, a, b []int32) ([][2]int, error) {
	n, m := len(a), len(b)
	max := n + m
	if max > maxEdits {
		max = maxEdits
	}
	off := max + 1
	v := make([]int, 2*max+3)
	trace := make([][]int, 0, 64)
	found := -1
	work := 0
	for d := 0; d <= max && found < 0; d++ {
		if ctx.Err() != nil {
			return nil, ErrTooCostly
		}
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			from := x
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			if work += x - from + 1; work > maxWork {
				return nil, ErrTooCostly
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = d
				break
			}
		}
		snap := make([]int, 2*d+1)
		copy(snap, v[off-d:off+d+1])
		trace = append(trace, snap)
	}
	if found < 0 {
		return nil, nil
	}
	var pairs [][2]int
	x, y := n, m
	for d := found; d > 0; d-- {
		k := x - y
		prev := trace[d-1]
		at := func(kk int) int { return prev[kk+(d-1)] }
		var pk int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(pk)
		py := px - pk
		var mx, my int
		if pk == k+1 {
			mx, my = px, py+1
		} else {
			mx, my = px+1, py
		}
		for x > mx && y > my {
			x--
			y--
			pairs = append(pairs, [2]int{x, y})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		x--
		y--
		pairs = append(pairs, [2]int{x, y})
	}
	return pairs, nil
}
