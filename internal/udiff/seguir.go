package udiff

// Seguir líneas de una versión de un archivo a otra, para que lo dicho sobre una línea no se pierda cuando el archivo cambia en
// otras.

import (
	"context"

	"jighub/internal/blame"
	"jighub/internal/tope"
)

// KeptLines dice dónde quedó cada línea de oldText en newText: at[i] es el número (desde 1) que tiene ahora la línea i+1, o 0 si
// cambió o se quitó. El salto final no cuenta. ok es falso si no se pudieron comparar (los topes de Make).
func KeptLines(ctx context.Context, oldText, newText string) (at []int32, ok bool) {
	if tooLong(oldText) || tooLong(newText) {
		return nil, false
	}
	a, _ := lines(oldText)
	b, _ := lines(newText)
	at = make([]int32, len(a))
	if oldText == newText {
		for i := range at {
			at[i] = int32(i + 1)
		}
		return at, true
	}
	release, free := tope.Compare.Acquire(ctx)
	if !free {
		return nil, false
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, maxTime)
	defer cancel()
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
	match, err := blame.Match(ctx, toIDs(a), toIDs(b))
	if err != nil {
		return nil, false
	}
	for j, i := range match {
		if i >= 0 && i < len(at) {
			at[i] = int32(j + 1)
		}
	}
	return at, true
}

// Moved sitúa el tramo line–end en la versión de at (KeptLines). Solo si todas sus líneas siguen, y seguidas: lo dicho sobre un
// tramo que cambió no se traslada. end menor que line cuenta como esa sola línea.
func Moved(at []int32, line, end int) (int, int, bool) {
	last := max(line, end)
	if line < 1 || last > len(at) || at[line-1] == 0 {
		return 0, 0, false
	}
	shift := int(at[line-1]) - line
	for n := line + 1; n <= last; n++ {
		if int(at[n-1]) != n+shift {
			return 0, 0, false
		}
	}
	if end >= line {
		end += shift
	}
	return line + shift, end, true
}
