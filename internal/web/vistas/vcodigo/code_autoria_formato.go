package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// txList escribe «@3», «@3 y @5» o «@3, @5 y @9»; de más de ocho, cuántos quedan.
func txList(txs []uint64) string {
	const most = 8
	var names []string
	for _, tx := range txs[:min(len(txs), most)] {
		names = append(names, vbase.At(tx))
	}
	if n := len(txs) - most; n > 0 {
		return strings.Join(names, ", ") + " y " + vbase.Plural(n, "cambio más", "cambios más")
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " y " + names[len(names)-1]
}

func skippedTitle(tx uint64) string { return "Se saltó " + vbase.At(tx) + " (solo formato)" }
