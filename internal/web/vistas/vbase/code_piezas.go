package vbase

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/stl"
	"jighub/internal/textos"
)

// KindSTL es una pieza 3D en STL.
const KindSTL FileKind = "pieza"

// STLVM es el dibujo de una pieza desde el lado pedido.
type STLVM struct {
	View      string
	Views     []string
	Drawing   stl.Drawing
	Size      string // ancho × fondo × alto
	Discarded int
}

var stlViewNames = map[string]idioma.Texto{"isometrica": textos.CodigoVerIsometrica, "frente": textos.CodigoVerFrente, "lado": textos.CodigoVerLado, "arriba": textos.CodigoVerArriba}

func stlViewName(ctx context.Context, v string) string { return stlViewNames[v].T(ctx) }

func stlLabel(ctx context.Context, vm FileVM) string {
	return textos.CodigoVerDibujoDe.T(ctx, vm.Name, stlViewName(ctx, vm.V.STL.View), vm.V.STL.Size)
}
