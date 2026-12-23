package comparar

// Movidos que además cambiaron (docs/diseno/COMPARAR-PROYECTOS.md). jig no da renombres entre proyectos: entre lo que quedó como
// quitado y añadido se busca, leyendo los dos, el par que comparte al menos la mitad de sus líneas, como hace git.

import (
	"context"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"jighub/internal/claves"
)

const (
	// Un archivo más pequeño o más grande que esto no se empareja por parecido.
	minSimilarSize = 64
	maxSimilarSize = 256 << 10
	// maxSimilar son los archivos que se leen de cada lado.
	maxSimilar = 30
	// minShared son las líneas que dos archivos tienen que compartir, además de la mitad.
	minShared = 3
)

// lineKeys son las líneas que dicen algo, sin sus espacios de los lados, con las veces que sale cada una.
func lineKeys(data []byte) (keys map[string]int, total int) {
	keys = map[string]int{}
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); len(l) >= 3 {
			keys[l]++
			total++
		}
	}
	return keys, total
}

// likeness es qué parte del más largo está en el otro; 0 si comparten muy poco para decir nada.
func likeness(a map[string]int, na int, b map[string]int, nb int) float64 {
	shared := 0
	for l, n := range a {
		shared += min(n, b[l])
	}
	if shared < minShared {
		return 0
	}
	return float64(shared) / float64(max(na, nb))
}

type candidate struct {
	at    int // en Result.Files
	keys  map[string]int
	lines int
}

// candidates escoge lo que se va a leer: quitados (o añadidos) de texto y de tamaño razonable. Si son demasiados, primero los que
// se llaman igual que alguno del otro lado.
func (r *Result) candidates(op string, other map[string]bool) []int {
	var named, rest []int
	for i, f := range r.Files {
		size := f.HeadSize
		if op == OpDelete {
			size = f.BaseSize
		}
		if f.Op != op || f.content == "" || size < minSimilarSize || size > maxSimilarSize {
			continue
		}
		if other[path.Base(f.Path)] {
			named = append(named, i)
		} else {
			rest = append(rest, i)
		}
	}
	out := append(named, rest...)
	return out[:min(len(out), maxSimilar)]
}

// pairEdited junta un quitado y un añadido parecidos en un movido que cambió. Cada uno es el más parecido del otro y sin
// empates: en la duda se quedan como quitado y añadido.
func (r *Result) pairEdited(ctx context.Context, jc Jig, p Pair) {
	names := map[string]map[string]bool{OpAdd: {}, OpDelete: {}}
	for _, f := range r.Files {
		if set := names[f.Op]; set != nil {
			set[path.Base(f.Path)] = true
		}
	}
	gone, came := r.candidates(OpDelete, names[OpAdd]), r.candidates(OpAdd, names[OpDelete])
	if len(gone) == 0 || len(came) == 0 {
		return
	}
	read := func(s Side, list []int) (out []candidate) {
		for _, i := range list {
			if ctx.Err() != nil {
				return out
			}
			data, _, err := jc.ReadFile(s.on(ctx), s.Project.JigdProject, s.Tx, r.Files[i].Path, maxSimilarSize)
			if err != nil || claves.Binary(data) || !utf8.Valid(data) { // no se pudo leer: se queda como está
				continue
			}
			keys, n := lineKeys(data)
			out = append(out, candidate{i, keys, n})
		}
		return out
	}
	old, now := read(p.Base, gone), read(p.Head, came)
	// best es, para cada uno de un lado, el único más parecido del otro.
	best := func(from, to []candidate) map[int]int {
		out := map[int]int{}
		for _, a := range from {
			top, found, tied := 0.5, -1, false
			for _, b := range to {
				switch score := likeness(a.keys, a.lines, b.keys, b.lines); {
				case score > top || (found < 0 && score == top):
					top, found, tied = score, b.at, false
				case found >= 0 && score == top:
					tied = true
				}
			}
			if found >= 0 && !tied {
				out[a.at] = found
			}
		}
		return out
	}
	forward, back := best(old, now), best(now, old)
	drop := map[int]bool{}
	for from, to := range forward {
		if back[to] != from {
			continue
		}
		was, moved := r.Files[from], &r.Files[to]
		moved.Op, moved.OldPath, moved.BaseSize, moved.Edited = OpRename, was.Path, was.BaseSize, true
		drop[from] = true
		r.Added, r.Removed, r.Edited = r.Added-1, r.Removed-1, r.Edited+1
	}
	if len(drop) == 0 {
		return
	}
	i := -1
	r.Files = slices.DeleteFunc(r.Files, func(Change) bool { i++; return drop[i] })
}
