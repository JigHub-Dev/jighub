package analysis

// La cobertura de lo que un cambio añade: de sus líneas nuevas, cuántas miden los informes y cuántas cubren. La usan el umbral
// de una propuesta, la página de un @N y `changed=true` en la API.

// AddedTotals cuenta, de las líneas añadidas (por archivo, pares [desde, hasta]), las que miden los informes y las cubiertas.
// Una línea que cubre cualquiera de ellos cuenta como cubierta.
func AddedTotals(files []File, added map[string][]int32) (covered, total int64) {
	hit, miss := map[string][]int32{}, map[string][]int32{}
	for _, f := range files {
		hit[f.Path] = append(hit[f.Path], f.Hit...)
		miss[f.Path] = append(miss[f.Path], f.Miss...)
	}
	return addedTotals(added, hit, miss)
}

func addedTotals(added, hit, miss map[string][]int32) (covered, total int64) {
	for path, ranges := range added {
		changed := mergeRanges(ranges)
		covered += overlap(changed, mergeRanges(hit[path]))
		total += overlap(changed, mergeRanges(append(append([]int32(nil), hit[path]...), miss[path]...)))
	}
	return covered, total
}

// OnlyAdded deja en f solo lo de las líneas añadidas. Total 0: el informe no mide ninguna.
func OnlyAdded(f File, added []int32) File {
	changed := mergeRanges(added)
	hit, miss := intersect(changed, mergeRanges(f.Hit)), intersect(changed, mergeRanges(f.Miss))
	f.Hit, f.Miss = hit, miss
	f.Covered = int(overlap(changed, mergeRanges(hit)))
	f.Total = f.Covered + int(overlap(changed, mergeRanges(miss)))
	return f
}

// Without son las líneas de added que no están en drop, como pares seguidos.
func Without(added, drop []int32) []int32 {
	var out []int32
	gone := mergeRanges(drop)
	j := 0
	for _, r := range mergeRanges(added) {
		from := r[0]
		for j < len(gone) && gone[j][1] < from {
			j++
		}
		for k := j; k < len(gone) && gone[k][0] <= r[1]; k++ {
			if gone[k][0] > from {
				out = append(out, from, gone[k][0]-1)
			}
			from = max(from, gone[k][1]+1)
		}
		if from <= r[1] {
			out = append(out, from, r[1])
		}
	}
	return out
}

// intersect son los tramos que están en las dos listas ya fundidas, como pares seguidos.
func intersect(a, b [][2]int32) []int32 {
	var out []int32
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if from, to := max(a[i][0], b[j][0]), min(a[i][1], b[j][1]); from <= to {
			out = append(out, from, to)
		}
		if a[i][1] < b[j][1] {
			i++
		} else {
			j++
		}
	}
	return out
}
