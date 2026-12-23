package web

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"jighub/internal/stl"
	"jighub/internal/store"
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

func stlSize(s [3]float64) string {
	f := func(x float64) string { return strconv.FormatFloat(x, 'g', 5, 64) }
	return f(s[0]) + " × " + f(s[1]) + " × " + f(s[2])
}

// visorSTL dibuja un .stl (docs/diseno/TIPOS-DE-ARCHIVO.md). El archivo es de cualquiera: internal/stl lo acota y aquí solo
// salen números en los trazos.
func (s *Server) visorSTL(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= stl.MaxBytes
		return false
	}
	if vm.Info.Size > stl.MaxBytes {
		return vm.fall("El archivo pesa %s: es demasiado grande para dibujarlo (el tope es %s).", humanSize(vm.Size), humanSize(stl.MaxBytes))
	}
	m, err := memo(s.cache, "pieza:"+jigKey(p)+":"+vm.Info.Hash, forever, func() (*stl.Mesh, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, stl.MaxBytes)
		if err != nil {
			return nil, err
		}
		return stl.Parse(data)
	})
	switch {
	case errors.Is(err, stl.ErrTooBig):
		return vm.fall("La pieza tiene más de %s triángulos: no se dibuja.", thousands(stl.MaxTriangles))
	case errors.Is(err, stl.ErrNotSTL):
		return vm.fall("No se puede dibujar: %s.", err.Error())
	case err != nil:
		return vm.fall("%s", "No se pudo leer la pieza para dibujarla.")
	}
	view := vm.V.Angle
	if !slices.Contains(stl.Views, view) {
		view = stl.Views[0]
	}
	vm.Kind, vm.BState = KindSTL, BlameNone
	vm.V.Alt = true
	vm.V.STL = &STLVM{View: view, Views: stl.Views, Drawing: m.Draw(view), Size: stlSize(m.Size), Discarded: m.Discarded}
	vm.V.Meta = pluralMiles(m.Triangles, "triángulo", "triángulos") + " · " + humanSize(vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
