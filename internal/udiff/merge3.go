package udiff

import (
	"context"
	"slices"
	"strings"

	"jighub/internal/blame"
	"jighub/internal/tope"
)

// Merge3 mezcla por líneas dos textos que salieron de base. Lo que solo cambió un lado entra; lo que los dos cambiaron igual
// entra una vez; si cambiaron distinto el mismo tramo (o tramos pegados), ok es false y no hay resultado. Tampoco lo hay si los
// textos pasan de los topes de una comparación (ver Make) o no queda hueco para compararlos.
func Merge3(ctx context.Context, base, mine, theirs string) (merged string, ok bool) {
	if tooLong(base) || tooLong(mine) || tooLong(theirs) {
		return "", false
	}
	release, free := tope.Compare.Acquire(ctx)
	if !free {
		return "", false
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, maxTime)
	defer cancel()
	o, a, b := markedLines(base), markedLines(mine), markedLines(theirs)
	ids := map[string]int32{}
	toIDs := func(ls []string) []int32 {
		out := make([]int32, len(ls))
		for i, l := range ls {
			id, seen := ids[l]
			if !seen {
				id = int32(len(ids) + 1)
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	oi, ai, bi := toIDs(o), toIDs(a), toIDs(b)
	// inverso[i] es la línea del otro texto que coincide con la línea i de base, o -1.
	inverse := func(other []int32) ([]int, error) {
		match, err := blame.Match(ctx, oi, other)
		if err != nil {
			return nil, err
		}
		out := make([]int, len(o))
		for i := range out {
			out[i] = -1
		}
		for j, i := range match {
			if i >= 0 {
				out[i] = j
			}
		}
		return out, nil
	}
	toA, errA := inverse(ai)
	toB, errB := inverse(bi)
	if errA != nil || errB != nil {
		return "", false
	}

	var res []string
	lo, al, bl := 0, 0, 0
	chunk := func(hi, ah, bh int) bool {
		was, x, y := o[lo:hi], a[al:ah], b[bl:bh]
		switch {
		case slices.Equal(x, was):
			res = append(res, y...)
		case slices.Equal(y, was), slices.Equal(x, y):
			res = append(res, x...)
		default:
			return false
		}
		return true
	}
	for i := range o {
		// Un punto de encuentro es una línea de base que los dos lados conservan.
		j, k := toA[i], toB[i]
		if j < al || k < bl {
			continue
		}
		if !chunk(i, j, k) {
			return "", false
		}
		res = append(res, o[i])
		lo, al, bl = i+1, j+1, k+1
	}
	if !chunk(len(o), len(a), len(b)) {
		return "", false
	}
	var sb strings.Builder
	for i, l := range res {
		text, noEOL := strings.CutSuffix(l, "\x00")
		sb.WriteString(text)
		// Una línea sin salto que dejó de ser la última lo recupera.
		if !noEOL || i < len(res)-1 {
			sb.WriteByte('\n')
		}
	}
	return sb.String(), true
}
