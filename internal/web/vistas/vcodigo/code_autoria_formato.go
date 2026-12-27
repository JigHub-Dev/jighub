package vcodigo

import (
	"context"
	"strings"

	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// txList escribe «@3», «@3 y @5» o «@3, @5 y @9»; de más de ocho, cuántos quedan.
func txList(ctx context.Context, txs []uint64) string {
	const most = 8
	var names []string
	for _, tx := range txs[:min(len(txs), most)] {
		names = append(names, vbase.At(tx))
	}
	if n := len(txs) - most; n > 0 {
		return strings.Join(names, ", ") + " " + textos.RevisionCompararAutoriaCambiosMas.T(ctx, n)
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " " + textos.RevisionCompararAutoriaY.T(ctx) + " " + names[len(names)-1]
}

func skippedTitle(ctx context.Context, tx uint64) string {
	return textos.RevisionCompararAutoriaSeSalto.T(ctx, vbase.At(tx))
}
