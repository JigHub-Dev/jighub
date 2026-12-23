package vbase

import (
	"strconv"
)

func At(tx uint64) string { return "@" + strconv.FormatUint(tx, 10) }

// pathHref lleva a la carpeta o archivo rel en este @N sin saber cuál es: la ruta de archivo redirige si es carpeta.
func (l CodeLinks) PathHref(rel string) string {
	if rel == "" {
		return l.Tree("")
	}
	return l.File(rel)
}

func ColsClass(c int) string {
	for _, b := range []int{80, 100, 120, 160, 200, 300, 400, 600, 800, 1200, 2000, 4000} {
		if c <= b {
			return "cols-" + strconv.Itoa(b)
		}
	}
	return "cols-4000"
}

func LineNum(i int) string { return strconv.Itoa(i + 1) }

func ChunkRange(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func (l CodeLinks) CodeAt(tx uint64) CodeLinks {
	return CodeLinks{Base: l.Base, Trunk: l.Trunk, Tx: tx}
}
