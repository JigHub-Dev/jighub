package vbase

import (
	"jighub/internal/stl"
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

var stlViewNames = map[string]string{"isometrica": "Isométrica", "frente": "Frente", "lado": "Lado", "arriba": "Arriba"}

func stlViewName(v string) string { return stlViewNames[v] }

func stlLabel(vm FileVM) string {
	return "Dibujo de " + vm.Name + ", vista " + stlViewName(vm.V.STL.View) + ", " + vm.V.STL.Size
}
